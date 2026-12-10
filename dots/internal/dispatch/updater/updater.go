// Package updater implements the dotfiles repository update worker.
package updater

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"goodkind.io/.dotfiles/internal/catalog"
	"goodkind.io/.dotfiles/internal/clock"
	"goodkind.io/.dotfiles/internal/cmdexec"
	"goodkind.io/.dotfiles/internal/gitdir"
	"goodkind.io/.dotfiles/internal/runner"
	syncer "goodkind.io/.dotfiles/internal/sync"
	"goodkind.io/.dotfiles/internal/sync/common"
	"goodkind.io/.dotfiles/internal/sync/platform/macos"
	"goodkind.io/.dotfiles/internal/sync/repository"
	"goodkind.io/.dotfiles/internal/sync/workspace"
	"goodkind.io/.dotfiles/internal/telemetry"
	"goodkind.io/.dotfiles/internal/util"
)

const dotfilesEnvKey = "DOTDOTFILES"

// Run executes the background updater worker, checking for new commits and running weekly maintenance.
func Run(
	ctx context.Context,
	dotfiles string,
	statusDir string,
	weeklyMarkerPath string,
	weeklyHours int64,
	notifyLogPath string,
	dispatchLogger *telemetry.Logger,
) error {
	ctx = telemetry.WithRun(ctx)
	if _, isWorktree := gitdir.LinkedWorktree(ctx, dotfiles, dispatchLogger); isWorktree {
		dispatchLogger.InfoContext(ctx, "updater: linked worktree, running sync dry run")
		if statusDir != "" {
			_ = os.WriteFile(filepath.Join(statusDir, "status"), []byte("sync"), 0o600)
		}

		return runSyncOnly(ctx, dotfiles, dispatchLogger)
	}

	notifyf := func(level string, message string) {
		if err := telemetry.Notify(
			level,
			message,
			notifyLogPath,
			telemetry.RunID(ctx),
		); err != nil {
			dispatchLogger.WarnContextWithErr(ctx, "notification write failed", err)
		}
	}

	if !hasInternet(ctx) {
		dispatchLogger.InfoContext(ctx, "updater: no internet, skipping")
		return nil
	}

	// A dots binary from before the zinit installer can pull the commit that
	// removed lib/zinit. The next binary installs zinit when it is missing.
	if err := workspace.InstallZinit(ctx, true, dispatchLogger); err != nil {
		dispatchLogger.WarnContextWithErr(ctx, "updater: installing zinit failed", err)
		notifyf("warn", "zinit is missing and could not be installed; run dots sync")
	}

	pulled, oldSHA, newSHA, err := repository.UpdateRepo(ctx, dotfiles, dispatchLogger)
	if err != nil {
		dispatchLogger.ErrorContextWithErr(ctx, "updater: fetch failed", err)
		return nil
	}

	if pulled {
		if oldSHA != "" && newSHA != "" {
			dispatchLogger.InfoContext(
				ctx,
				fmt.Sprintf(
					"updater: new changes found (%s -> %s), running sync",
					truncateSHA(oldSHA),
					truncateSHA(newSHA),
				),
			)
		} else {
			dispatchLogger.InfoContext(ctx, "updater: new changes found, running sync")
		}

		if statusDir != "" {
			_ = os.WriteFile(filepath.Join(statusDir, "status"), []byte("sync"), 0o600)
		}

		if err := runSyncOnly(ctx, dotfiles, dispatchLogger); err != nil {
			dispatchLogger.WarnContextWithErr(ctx, "updater: sync step failed", err)
			notifyf("warn", "Dotfiles sync completed with non-critical issues")
		}

		notifyf("success", "Dotfiles updated in background")

		return nil
	}

	if !needsWeeklyUpdate(weeklyMarkerPath, weeklyHours) {
		dispatchLogger.InfoContext(ctx, "updater: no new changes and weekly update not due")
		return nil
	}

	lastUpdateDate := epochToDate(readEpoch(weeklyMarkerPath))
	dispatchLogger.InfoContext(
		ctx,
		fmt.Sprintf("updater: weekly update due (last: %s), running weekly update", lastUpdateDate),
	)
	if statusDir != "" {
		_ = os.WriteFile(filepath.Join(statusDir, "status"), []byte("weekly"), 0o600)
	}

	if err := doWeeklyUpdate(ctx, dotfiles, weeklyMarkerPath, dispatchLogger); err != nil {
		dispatchLogger.ErrorContextWithErr(ctx, "updater: weekly update failed", err)
		notifyf("warn", "Weekly sync completed with non-critical issues")

		return err
	}

	notifyf("success", "Weekly sync completed (zinit, nvim, repair)")

	return nil
}

func runSyncOnly(ctx context.Context, dotfiles string, dispatchLogger *telemetry.Logger) error {
	if dotfiles != "" {
		_ = os.Setenv(dotfilesEnvKey, dotfiles)
	}

	runErr := syncer.Run(
		ctx,
		syncer.Options{
			RepairMode:     false,
			QuickMode:      true,
			SkipGit:        true,
			SkipNetwork:    false,
			SkipCorpusSync: false,
			SkipCursorSync: true,
			DryRun:         false,
			UseDefaults:    true,
			StrictMode:     false,
		},
	)
	if runErr != nil {
		dispatchLogger.WarnContextWithErr(ctx, "updater: sync exited with non-zero status", runErr)
		slog.WarnContext(ctx, "updater: sync exited with non-zero status", "err", runErr)

		return fmt.Errorf("running sync: %w", runErr)
	}

	dispatchLogger.InfoContext(ctx, "updater: sync exited successfully")

	return nil
}

func doWeeklyUpdate(
	ctx context.Context,
	dotfiles string,
	weeklyMarkerPath string,
	dispatchLogger *telemetry.Logger,
) error {
	if dotfiles != "" {
		_ = os.Setenv(dotfilesEnvKey, dotfiles)
	}

	runErr := syncer.Run(
		ctx,
		syncer.Options{
			RepairMode:     true,
			QuickMode:      false,
			SkipGit:        true,
			SkipNetwork:    false,
			SkipCorpusSync: false,
			SkipCursorSync: true,
			DryRun:         false,
			UseDefaults:    true,
			StrictMode:     false,
		},
	)
	if runErr != nil {
		dispatchLogger.WarnContextWithErr(
			ctx,
			"updater: weekly sync exited with non-zero status",
			runErr,
		)
		slog.WarnContext(ctx, "updater: weekly sync exited with non-zero status", "err", runErr)

		return fmt.Errorf("running weekly sync: %w", runErr)
	}

	dispatchLogger.InfoContext(ctx, "updater: weekly sync exited successfully")

	zinitPath := filepath.Join(util.ZinitDir(), "zinit.zsh")
	if _, err := os.Stat(zinitPath); err == nil {
		_, _ = cmdexec.OutputWithLoggerAndEnv(
			ctx,
			dispatchLogger,
			os.Environ(),
			"zsh",
			"-c",
			"source \"$1\"; zinit update --all --quiet",
			"zsh",
			zinitPath,
		)
	}

	doBrewUpgrade(ctx, dispatchLogger)
	doAptUpgrade(ctx, dispatchLogger)

	now := strconv.FormatInt(clock.Now().Unix(), 10)
	if weeklyMarkerPath == "" {
		if homeDir, homeErr := os.UserHomeDir(); homeErr == nil {
			weeklyMarkerPath = filepath.Join(homeDir, ".cache", "dotfiles", "weekly_update")
		}
	}

	if weeklyMarkerPath != "" {
		cleanMarker := filepath.Clean(weeklyMarkerPath)
		if markerRoot, rootErr := os.OpenRoot(filepath.Dir(cleanMarker)); rootErr == nil {
			_ = markerRoot.WriteFile(filepath.Base(cleanMarker), []byte(now), 0o600)
			_ = markerRoot.Close()
		}
	}

	return nil
}

func needsWeeklyUpdate(weekPath string, weekDurationHours int64) bool {
	slog.Info("updater: needsWeeklyUpdate", "weekPath", weekPath)
	if _, err := os.Stat(weekPath); err != nil {
		return true
	}

	raw, err := os.ReadFile(weekPath)
	if err != nil {
		return true
	}

	last, err := strconv.ParseInt(strings.TrimSpace(string(raw)), 10, 64)
	if err != nil {
		currentTimestamp := clock.Now().Unix()
		_ = os.WriteFile(weekPath, []byte(strconv.FormatInt(currentTimestamp, 10)), 0o600)

		return false
	}

	if weekDurationHours == 0 {
		weekDurationHours = 168
	}

	threshold := weekDurationHours * 60 * 60

	return clock.Now().Unix()-last > threshold
}

func hasInternet(ctx context.Context) bool {
	d := net.Dialer{
		Timeout: 2 * time.Second,
	}
	conn, err := d.DialContext(ctx, "tcp", "8.8.8.8:53")
	if err != nil {
		return false
	}

	_ = conn.Close()

	return true
}

func isUbuntu() bool {
	content, err := os.ReadFile("/etc/os-release")
	if err != nil {
		return false
	}

	text := string(content)

	return strings.Contains(text, "ID=ubuntu") || strings.Contains(text, "NAME=\"Ubuntu\"")
}

func epochToDate(value int64) string {
	return time.Unix(value, 0).Format(time.RFC3339)
}

func readEpoch(path string) int64 {
	raw, err := os.ReadFile(path)
	if err != nil {
		return 0
	}

	timestamp, err := strconv.ParseInt(strings.TrimSpace(string(raw)), 10, 64)
	if err != nil {
		return 0
	}

	return timestamp
}

func truncateSHA(value string) string {
	const width = 7
	if len(value) <= width {
		return value
	}

	return value[:width]
}

func doBrewUpgrade(ctx context.Context, dispatchLogger *telemetry.Logger) {
	doBrewUpgradeWith(
		ctx,
		dispatchLogger,
		runtime.GOOS,
		realBrewCommands{},
		catalog.DefaultPackageConfig(),
	)
}

type brewCommandRunner interface {
	HasCommand(name string) bool
	CommandSucceeds(ctx context.Context, command string, args ...string) bool
	Output(
		ctx context.Context,
		logger *telemetry.Logger,
		command string,
		args ...string,
	) (string, error)
}

type realBrewCommands struct{}

func (realBrewCommands) HasCommand(name string) bool {
	return runner.HasCommand(name)
}

func (realBrewCommands) CommandSucceeds(ctx context.Context, command string, args ...string) bool {
	_, err := cmdexec.OutputWithLoggerAndEnv(ctx, nil, nil, command, args...)
	return err == nil
}

func (realBrewCommands) Output(
	ctx context.Context,
	logger *telemetry.Logger,
	command string,
	args ...string,
) (string, error) {
	output, err := cmdexec.OutputWithLogger(ctx, logger, command, args...)
	if err != nil {
		slog.WarnContext(ctx, "updater: brew command", "command", command, "err", err)
		return output, fmt.Errorf("run %s: %w", command, err)
	}

	return output, nil
}

func doBrewUpgradeWith(
	ctx context.Context,
	dispatchLogger *telemetry.Logger,
	goos string,
	commands brewCommandRunner,
	cfg *catalog.PackageConfig,
) {
	if goos != "darwin" {
		return
	}

	if commands == nil || !commands.HasCommand("brew") {
		return
	}

	macos.TrustCatalogTaps(ctx, commands, cfg)
	_, _ = commands.Output(ctx, dispatchLogger, "brew", "update")
	_, _ = commands.Output(ctx, dispatchLogger, "brew", "upgrade")
	_, _ = commands.Output(ctx, dispatchLogger, "brew", "upgrade", "--cask", "--greedy")
	_, _ = commands.Output(ctx, dispatchLogger, "brew", "cleanup", "--prune=all")
}

func doAptUpgrade(ctx context.Context, dispatchLogger *telemetry.Logger) {
	if runtime.GOOS != "linux" || !isUbuntu() {
		return
	}

	if !runner.HasCommand("apt-get") {
		return
	}

	if _, err := common.OutputDebianPrivilegedCommand(
		ctx,
		dispatchLogger,
		"apt-get",
		"update",
	); err != nil {
		return
	}

	_, _ = common.OutputDebianPrivilegedCommand(
		ctx,
		dispatchLogger,
		"env",
		"DEBIAN_FRONTEND=noninteractive",
		"apt-get",
		"-y",
		"-o",
		"Dpkg::Options::=--force-confdef",
		"-o",
		"Dpkg::Options::=--force-confold",
		"dist-upgrade",
	)
	_, _ = common.OutputDebianPrivilegedCommand(ctx, dispatchLogger, "apt-get", "-y", "autoremove")
}
