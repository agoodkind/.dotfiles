// Package repository implements git repository sync operations.
package repository

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"goodkind.io/.dotfiles/internal/clock"
	"goodkind.io/.dotfiles/internal/cmdexec"
	"goodkind.io/.dotfiles/internal/gitdir"
	"goodkind.io/.dotfiles/internal/telemetry"
)

var (
	errUpdateBlocked = errors.New("cannot update dotfiles")
	errDiverged      = errors.New("reconcile local history with origin/main before updating")
	errRemoteStatus  = errors.New("cannot determine remote status")
)

type remoteStatusCode string

const (
	dotfilesEnvKey                        = "DOTDOTFILES"
	remoteStatusUpToDate remoteStatusCode = "up-to-date"
	remoteStatusAhead    remoteStatusCode = "ahead"
	remoteStatusDiverged remoteStatusCode = "diverged"
	remoteStatusBehind   remoteStatusCode = "behind"
	remoteStatusUnknown  remoteStatusCode = "unknown"
)

// UpdateRepo fetches and fast-forwards the dotfiles git repository, returning whether commits were pulled and the old/new SHAs.
func UpdateRepo(
	ctx context.Context,
	dotfiles string,
	logger *telemetry.Logger,
) (bool, string, string, error) {
	if dotfiles == "" {
		homeDir, err := os.UserHomeDir()
		if err != nil {
			slog.ErrorContext(ctx, "repository: UpdateRepo: resolving home dir", "err", err)

			return false, "", "", fmt.Errorf("resolving home directory: %w", err)
		}

		dotfiles = filepath.Join(homeDir, ".dotfiles")
	}

	_ = os.Setenv(dotfilesEnvKey, dotfiles)

	oldSHA, err := headRevision(ctx, dotfiles, logger)
	if err != nil {
		return false, "", "", err
	}

	if err := runDotfilesUpdate(ctx, dotfiles, logger); err != nil {
		return false, "", "", err
	}

	newSHA, err := headRevision(ctx, dotfiles, logger)
	if err != nil {
		return false, "", "", err
	}

	return oldSHA != newSHA, oldSHA, newSHA, nil
}

func headRevision(ctx context.Context, dotfiles string, logger *telemetry.Logger) (string, error) {
	output, err := cmdexec.OutputWithLoggerAndEnv(
		ctx,
		logger,
		nil,
		"git",
		"-C",
		dotfiles,
		"rev-parse",
		"HEAD",
	)
	if err != nil {
		slog.ErrorContext(ctx, "reading checkout revision", "err", err)

		return "", fmt.Errorf("running git rev-parse HEAD: %w", err)
	}

	return strings.TrimSpace(output), nil
}

// UpdateGitRepoSync returns the updated revision or skips Git.
func UpdateGitRepoSync(
	ctx context.Context,
	skipGit bool,
	logger *telemetry.Logger,
) (string, error) {
	if skipGit {
		return "", nil
	}

	pulled, _, revision, err := UpdateRepo(ctx, os.Getenv(dotfilesEnvKey), logger)
	if pulled {
		slog.DebugContext(ctx, "repository: synced")
	}

	return revision, err
}

func runDotfilesUpdate(ctx context.Context, dotfiles string, logger *telemetry.Logger) error {
	layout, layoutErr := gitdir.Resolve(ctx, dotfiles, logger)
	reason := checkDotfilesGitHealth(ctx, dotfiles, layout, logger)
	if reason != "" {
		return fmt.Errorf("%w: %s", errUpdateBlocked, reason)
	}

	if layoutErr == nil {
		clearStaleGitLocks(ctx, layout, logger)
	}

	if err := cmdexec.RunWithLoggerAndEnv(
		ctx,
		logger,
		nil,
		"git",
		"-C",
		dotfiles,
		"fetch",
		"origin",
		"--prune",
		"--no-recurse-submodules",
	); err != nil {
		slog.WarnContext(ctx, "repository: fetching origin", "err", err)

		return fmt.Errorf("running git fetch: %w", err)
	}

	remoteStatus, ahead, err := getRemoteStatus(ctx, dotfiles, logger)
	if err != nil {
		return err
	}

	logger.InfoContext(ctx, "  remote status: "+string(remoteStatus))
	switch remoteStatus {
	case remoteStatusUpToDate:
		return nil
	case remoteStatusAhead:
		warnAhead(ctx, logger, ahead)

		return nil
	case remoteStatusDiverged:
		return errDiverged
	case remoteStatusBehind:
		// Git checks for conflicting paths before updating the index or checkout.
	case remoteStatusUnknown:
		return errRemoteStatus
	default:
		return fmt.Errorf("%w: %s", errRemoteStatus, remoteStatus)
	}

	if err := cmdexec.RunWithLoggerAndEnv(
		ctx,
		logger,
		nil,
		"git",
		"-C",
		dotfiles,
		"merge",
		"--ff-only",
		"--no-autostash",
		"--no-overwrite-ignore",
		"origin/main",
	); err != nil {
		slog.WarnContext(ctx, "fast-forwarding dotfiles", "err", err)

		return fmt.Errorf("fast-forward merge failed: %w", err)
	}

	return nil
}

func checkDotfilesGitHealth(
	ctx context.Context,
	dotfiles string,
	layout gitdir.Info,
	logger *telemetry.Logger,
) string {
	branch, err := cmdexec.OutputWithLoggerAndEnv(
		ctx,
		logger,
		nil,
		"git",
		"-C",
		dotfiles,
		"symbolic-ref",
		"-q",
		"HEAD",
	)
	if err != nil || strings.TrimSpace(branch) == "" {
		return "detached HEAD"
	}

	if gitCommandSucceeds(ctx, dotfiles, "rev-parse", "-q", "--verify", "MERGE_HEAD") {
		return "merge in progress"
	}

	// Rebase state is per-worktree, so it lives in the worktree git directory
	// rather than the shared one.
	gitDirPath := layout.GitDir
	if gitDirPath == "" {
		gitDirPath = filepath.Join(dotfiles, ".git")
	}

	if gitRoot, err := os.OpenRoot(filepath.Clean(gitDirPath)); err == nil {
		_, mergeErr := gitRoot.Stat("rebase-merge")
		_, applyErr := gitRoot.Stat("rebase-apply")
		_ = gitRoot.Close()
		if mergeErr == nil || applyErr == nil {
			return "rebase in progress"
		}
	}

	if output, err := cmdexec.OutputWithLoggerAndEnv(
		ctx,
		logger,
		nil,
		"git",
		"-C",
		dotfiles,
		"ls-files",
		"-u",
	); err == nil &&
		strings.TrimSpace(output) != "" {
		return "unmerged paths"
	}

	return ""
}

// staleLockAge is how old a git lock file must be before it is treated as
// abandoned. No real git operation holds a lock for anything close to this, so
// a lock older than this belongs to a process that died without cleaning up.
const staleLockAge = time.Hour

// gitLockNames are the lock files git creates inside a git directory. Any one
// of them left behind by a crashed process blocks later operations.
var gitLockNames = []string{
	"index.lock",
	"HEAD.lock",
	"config.lock",
	"shallow.lock",
	"packed-refs.lock",
	filepath.Join("objects", "info", "commit-graph-chain.lock"),
}

// clearStaleGitLocks removes abandoned lock files from the shared git
// directory and from every submodule git directory beneath it.
//
// Submodule git directories live under <common dir>/modules, so a lock left
// there fails `git checkout` inside the submodule while the parent repository
// looks healthy. Locks are removed only once they are older than
// [staleLockAge], since removing a lock a live git still holds would corrupt
// that operation.
func clearStaleGitLocks(ctx context.Context, layout gitdir.Info, logger *telemetry.Logger) {
	removed := make([]string, 0)

	for _, gitDir := range gitDirsToScan(layout) {
		gitRoot, openErr := os.OpenRoot(filepath.Clean(gitDir))
		if openErr != nil {
			continue
		}

		for _, lockName := range gitLockNames {
			lockInfo, err := gitRoot.Stat(lockName)
			if err != nil {
				continue
			}

			age := clock.Now().Sub(lockInfo.ModTime())
			if age < staleLockAge {
				continue
			}

			lockPath := filepath.Clean(filepath.Join(gitDir, lockName))
			if err := gitRoot.Remove(lockName); err != nil {
				slog.WarnContext(
					ctx,
					"repository: clearStaleGitLocks: removing stale lock",
					"path",
					lockPath,
					"err",
					err,
				)

				continue
			}

			removed = append(removed, fmt.Sprintf("%s (age %s)", lockPath, age.Round(time.Minute)))
		}

		_ = gitRoot.Close()
	}

	if len(removed) > 0 && logger != nil {
		logger.InfoContext(ctx, "  cleared stale git locks: "+strings.Join(removed, ", "))
	}
}

// gitDirsToScan returns the shared git directory plus every submodule git
// directory under it.
//
// Git nests a submodule's git directory by the submodule's path, so `lib/zinit`
// lands at <modules>/lib/zinit. The depth therefore varies with the submodule
// path and the tree must be walked rather than listed.
func gitDirsToScan(layout gitdir.Info) []string {
	gitDirs := make([]string, 0, 1)
	if layout.CommonDir != "" {
		gitDirs = append(gitDirs, layout.CommonDir)
	}

	modules := layout.ModulesDir()
	if modules == "" {
		return gitDirs
	}

	return append(gitDirs, subdirectories(filepath.Clean(modules))...)
}

// subdirectories returns every directory beneath root, at any depth. An
// unreadable directory contributes nothing rather than failing the caller,
// since a lock sweep is best effort.
func subdirectories(root string) []string {
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil
	}

	found := make([]string, 0, len(entries))
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}

		child := filepath.Join(root, entry.Name())
		found = append(found, child)
		found = append(found, subdirectories(child)...)
	}

	return found
}

func getRemoteStatus(
	ctx context.Context,
	dotfiles string,
	logger *telemetry.Logger,
) (remoteStatusCode, int, error) {
	counts, err := cmdexec.OutputWithLoggerAndEnv(
		ctx,
		logger,
		nil,
		"git",
		"-C",
		dotfiles,
		"rev-list",
		"--left-right",
		"--count",
		"HEAD...origin/main",
	)
	if err != nil {
		slog.ErrorContext(ctx, "comparing HEAD with origin/main", "err", err)

		return remoteStatusUnknown, 0, fmt.Errorf("comparing HEAD with origin/main: %w", err)
	}

	var ahead, behind int
	if _, err := fmt.Sscan(counts, &ahead, &behind); err != nil {
		slog.ErrorContext(ctx, "reading git revision counts", "err", err)

		return remoteStatusUnknown, 0, fmt.Errorf("reading git revision counts: %w", err)
	}

	switch {
	case ahead > 0 && behind > 0:
		return remoteStatusDiverged, ahead, nil
	case ahead > 0:
		return remoteStatusAhead, ahead, nil
	case behind > 0:
		return remoteStatusBehind, 0, nil
	default:
		return remoteStatusUpToDate, 0, nil
	}
}

func warnAhead(ctx context.Context, logger *telemetry.Logger, ahead int) {
	unit := "commits"
	if ahead == 1 {
		unit = "commit"
	}

	message := fmt.Sprintf("Local dotfiles are %d %s ahead of origin/main.", ahead, unit)
	logger.WarnContext(ctx, message)
	if os.Getenv("DOTFILES_BACKGROUND_DISPATCH") == "1" {
		logPath := os.Getenv("DOTFILES_DISPATCH_LOG")
		if err := telemetry.Notify("warn", message, logPath, telemetry.RunID(ctx)); err != nil {
			logger.WarnContextWithErr(ctx, "Could not queue the dotfiles warning", err)
		}
	}
}

func gitCommandSucceeds(ctx context.Context, worktree string, args ...string) bool {
	commandArgs := append([]string{"-C", worktree}, args...)
	_, err := cmdexec.OutputWithLoggerAndEnv(ctx, nil, nil, "git", commandArgs...)

	return err == nil
}

// LoadOverrides reads machine-specific override settings from the local environment.
func LoadOverrides() {
	homeDir, err := os.UserHomeDir()
	if err != nil {
		return
	}

	overrides := filepath.Join(homeDir, ".overrides.local")
	file, err := os.Open(filepath.Clean(overrides))
	if err != nil {
		return
	}
	defer file.Close()

	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}

		if after, ok := strings.CutPrefix(line, "export "); ok {
			line = strings.TrimSpace(after)
		}

		parts := strings.SplitN(line, "=", 2)
		if len(parts) != 2 {
			continue
		}

		key := strings.TrimSpace(parts[0])
		value := strings.Trim(parts[1], "\"'")
		if key != "" {
			_ = os.Setenv(key, value)
		}
	}
}
