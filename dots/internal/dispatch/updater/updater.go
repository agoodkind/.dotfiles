// Package updater implements the dotfiles repository update worker.
package updater

import (
	"context"
	"errors"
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

	job := backgroundSync{
		run:              syncer.Run,
		upgrade:          upgradePackages,
		notify:           notifyf,
		logger:           dispatchLogger,
		weeklyMarkerPath: weeklyMarkerPath,
	}
	if _, isWorktree := gitdir.LinkedWorktree(ctx, dotfiles, dispatchLogger); isWorktree {
		dispatchLogger.InfoContext(ctx, "updater: linked worktree, running sync dry run")
		if statusDir != "" {
			_ = os.WriteFile(filepath.Join(statusDir, "status"), []byte("sync"), 0o600)
		}

		return job.execute(ctx, dotfiles, worktreeDryRun)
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

		return job.execute(ctx, dotfiles, quickSync)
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

	return job.execute(ctx, dotfiles, weeklySync)
}

type syncMode int

const (
	quickSync syncMode = iota
	weeklySync
	worktreeDryRun
)

type backgroundSync struct {
	run              func(context.Context, syncer.Options) error
	upgrade          func(context.Context, *telemetry.Logger)
	notify           func(string, string)
	logger           *telemetry.Logger
	weeklyMarkerPath string
}

func (job backgroundSync) execute(ctx context.Context, dotfiles string, mode syncMode) error {
	if dotfiles != "" {
		if err := os.Setenv(dotfilesEnvKey, dotfiles); err != nil {
			slog.ErrorContext(ctx, "setting dotfiles directory", "err", err)

			return fmt.Errorf("setting dotfiles directory: %w", err)
		}
	}

	err := job.run(
		ctx,
		syncer.Options{
			RepairMode:     mode == weeklySync,
			QuickMode:      mode != weeklySync,
			SkipGit:        true,
			SkipNetwork:    false,
			SkipCorpusSync: false,
			SkipCursorSync: true,
			DryRun:         mode == worktreeDryRun,
			UseDefaults:    true,
			StrictMode:     false,
		},
	)
	if errors.Is(err, syncer.ErrSyncAlreadyRunning) {
		job.logger.InfoContext(ctx, "Another sync is running. The updater skipped this sync.")

		return nil
	}

	if err != nil {
		job.logger.ErrorContextWithErr(ctx, "updater: sync failed", err)
		job.notify("warn", "Background sync failed. Check the sync log.")

		return err
	}

	if mode == worktreeDryRun {
		return nil
	}

	if mode == quickSync {
		job.notify("success", "Dotfiles updated in background")

		return nil
	}

	job.logger.InfoContext(ctx, "updater: weekly sync exited successfully")
	job.upgrade(ctx, job.logger)
	if err := recordWeeklyUpdate(job.weeklyMarkerPath); err != nil {
		return err
	}

	job.notify("success", "Weekly sync completed (zinit, nvim, repair)")

	return nil
}

func upgradePackages(ctx context.Context, dispatchLogger *telemetry.Logger) {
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
}

func recordWeeklyUpdate(weeklyMarkerPath string) error {
	if weeklyMarkerPath == "" {
		homeDir, err := os.UserHomeDir()
		if err != nil {
			slog.Error("resolving weekly marker directory", "err", err)

			return fmt.Errorf("resolving weekly marker directory: %w", err)
		}

		weeklyMarkerPath = filepath.Join(homeDir, ".cache", "dotfiles", "weekly_update")
	}

	cleanMarker := filepath.Clean(weeklyMarkerPath)
	markerRoot, err := os.OpenRoot(filepath.Dir(cleanMarker))
	if err != nil {
		slog.Error("opening weekly marker directory", "err", err)

		return fmt.Errorf("opening weekly marker directory: %w", err)
	}

	defer markerRoot.Close()
	now := strconv.FormatInt(clock.Now().Unix(), 10)
	if err := markerRoot.WriteFile(filepath.Base(cleanMarker), []byte(now), 0o600); err != nil {
		slog.Error("recording weekly update", "err", err)

		return fmt.Errorf("recording weekly update: %w", err)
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
