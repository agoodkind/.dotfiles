// Package repository implements git repository sync operations.
package repository

import (
	"bufio"
	"context"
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

type remoteStatusCode string

const (
	dotfilesEnvKey                        = "DOTDOTFILES"
	remoteStatusUpToDate remoteStatusCode = "up-to-date"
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

	preSHA, err := cmdexec.OutputWithLoggerAndEnv(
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
		slog.ErrorContext(ctx, "repository: UpdateRepo: rev-parse HEAD", "err", err)
		return false, "", "", fmt.Errorf("running git rev-parse HEAD: %w", err)
	}

	output, err := runDotfilesUpdate(ctx, dotfiles, logger)
	if err != nil {
		return false, "", "", err
	}

	oldSHA, newSHA := parsePulledLine(output)
	if oldSHA == "" || newSHA == "" {
		postSHA, postErr := cmdexec.OutputWithLoggerAndEnv(
			ctx,
			logger,
			nil,
			"git",
			"-C",
			dotfiles,
			"rev-parse",
			"HEAD",
		)
		if postErr != nil {
			slog.ErrorContext(ctx, "repository: UpdateRepo: post rev-parse HEAD", "err", postErr)
			return false, "", "", fmt.Errorf("running git rev-parse HEAD: %w", postErr)
		}

		if strings.TrimSpace(preSHA) != strings.TrimSpace(postSHA) {
			return true, strings.TrimSpace(preSHA), strings.TrimSpace(postSHA), nil
		}

		return false, "", "", nil
	}

	return true, oldSHA, newSHA, nil
}

// UpdateGitRepoSync fetches the dotfiles repository unless skipGit is true.
func UpdateGitRepoSync(ctx context.Context, skipGit bool, logger *telemetry.Logger) error {
	if skipGit {
		return nil
	}

	pulled, _, _, err := UpdateRepo(ctx, os.Getenv(dotfilesEnvKey), logger)
	if pulled {
		slog.DebugContext(ctx, "repository: synced")
	}

	return err
}

func runDotfilesUpdate(
	ctx context.Context,
	dotfiles string,
	logger *telemetry.Logger,
) (string, error) {
	layout, layoutErr := gitdir.Resolve(ctx, dotfiles, logger)
	reason := checkDotfilesGitHealth(ctx, dotfiles, layout, logger)
	if reason != "" {
		return "", fmt.Errorf("skip: %s", reason)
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
		return "fetch failed", fmt.Errorf("running git fetch: %w", err)
	}

	remoteStatus := getRemoteStatus(ctx, dotfiles, "origin/main", logger)
	logger.InfoContext(ctx, "  remote status: "+remoteStatus)
	switch remoteStatusCode(remoteStatus) {
	case remoteStatusUpToDate:
		return "", nil
	case remoteStatusDiverged:
		return "", fmt.Errorf("local history diverged from origin/main, needs manual fix")
	case remoteStatusBehind:
		// continue below
	case remoteStatusUnknown:
		return "", fmt.Errorf("unable to determine remote status")
	default:
		return "", fmt.Errorf("unknown remote status: %s", remoteStatus)
	}

	hasChanges, err := hasLocalChanges(ctx, dotfiles, logger)
	if err != nil {
		return "", err
	}

	if hasChanges {
		conflicting, err := hasConflictingChanges(ctx, dotfiles, logger)
		if err != nil {
			return "", err
		}

		if conflicting {
			return "", fmt.Errorf("upstream changes conflict with local work (overlapping files)")
		}

		if err := cmdexec.RunWithLoggerAndEnv(
			ctx,
			logger,
			nil,
			"git",
			"-C",
			dotfiles,
			"stash",
			"--include-untracked",
		); err != nil {
			return "", fmt.Errorf("running git stash: %w", err)
		}
	}

	prePullHead, err := updateWithRevert(ctx, dotfiles, hasChanges, logger)
	if err != nil {
		return "", err
	}

	postPullHead, err := cmdexec.OutputWithLoggerAndEnv(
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
		if hasChanges {
			_ = restoreStashedChanges(ctx, dotfiles, logger)
		}

		return "", fmt.Errorf("running git rev-parse HEAD: %w", err)
	}

	pulled := strings.TrimSpace(prePullHead) != strings.TrimSpace(postPullHead)
	if hasChanges {
		if err := restoreStashedChanges(ctx, dotfiles, logger); err != nil {
			return "", err
		}
	}

	if pulled {
		return "pulled:" + strings.TrimSpace(prePullHead) + ":" + strings.TrimSpace(
			postPullHead,
		), nil
	}

	return "", nil
}

func restoreStashedChanges(ctx context.Context, dotfiles string, logger *telemetry.Logger) error {
	if err := cmdexec.RunWithLoggerAndEnv(
		ctx,
		logger,
		nil,
		"git",
		"-C",
		dotfiles,
		"stash",
		"pop",
		"--index",
	); err != nil {
		slog.ErrorContext(ctx, "repository: restoring stashed changes", "err", err)
		return fmt.Errorf("restoring stashed changes: %w", err)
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
	remoteRef string,
	logger *telemetry.Logger,
) string {
	latest, err := cmdexec.OutputWithLoggerAndEnv(
		ctx,
		logger,
		nil,
		"git",
		"-C",
		dotfiles,
		"rev-parse",
		remoteRef,
	)
	if err != nil || strings.TrimSpace(latest) == "" {
		return "unknown"
	}

	current, err := cmdexec.OutputWithLoggerAndEnv(
		ctx,
		logger,
		nil,
		"git",
		"-C",
		dotfiles,
		"rev-parse",
		"HEAD",
	)
	if err != nil || strings.TrimSpace(current) == "" {
		return "unknown"
	}

	latest = strings.TrimSpace(latest)
	current = strings.TrimSpace(current)
	if current == latest {
		return "up-to-date"
	}

	if isMergeBaseAncestor(ctx, dotfiles, current, latest) {
		return "behind"
	}

	if isMergeBaseAncestor(ctx, dotfiles, latest, current) {
		return "up-to-date"
	}

	return "diverged"
}

func isMergeBaseAncestor(
	ctx context.Context,
	dotfiles string,
	ancestor string,
	descendant string,
) bool {
	return gitCommandSucceeds(ctx, dotfiles, "merge-base", "--is-ancestor", ancestor, descendant)
}

func hasLocalChanges(ctx context.Context, dotfiles string, logger *telemetry.Logger) (bool, error) {
	output, err := cmdexec.OutputWithLoggerAndEnv(
		ctx,
		logger,
		nil,
		"git",
		"-C",
		dotfiles,
		"status",
		"--porcelain",
		"--untracked-files=no",
		"--ignore-submodules",
	)
	if err != nil {
		slog.ErrorContext(ctx, "repository: hasLocalChanges: git status", "err", err)
		return false, fmt.Errorf("running git status: %w", err)
	}

	return strings.TrimSpace(output) != "", nil
}

func hasConflictingChanges(
	ctx context.Context,
	dotfiles string,
	logger *telemetry.Logger,
) (bool, error) {
	upstream, err := cmdexec.OutputWithLoggerAndEnv(
		ctx,
		logger,
		nil,
		"git",
		"-C",
		dotfiles,
		"diff",
		"--name-only",
		"HEAD",
		"origin/main",
	)
	if err != nil {
		slog.ErrorContext(ctx, "repository: hasConflictingChanges: git diff", "err", err)
		return false, fmt.Errorf("running git diff: %w", err)
	}

	localChanged, err := cmdexec.OutputWithLoggerAndEnv(
		ctx,
		logger,
		nil,
		"git",
		"-C",
		dotfiles,
		"diff",
		"--name-only",
		"HEAD",
	)
	if err != nil {
		slog.ErrorContext(ctx, "repository: hasConflictingChanges: git diff local", "err", err)
		return false, fmt.Errorf("running git diff: %w", err)
	}

	upstreamSet := make(map[string]struct{})

	for line := range strings.SplitSeq(strings.TrimSpace(upstream), "\n") {
		line = strings.TrimSpace(line)
		if line != "" {
			upstreamSet[line] = struct{}{}
		}
	}

	for line := range strings.SplitSeq(strings.TrimSpace(localChanged), "\n") {
		line = strings.TrimSpace(line)
		if line != "" {
			if _, ok := upstreamSet[line]; ok {
				return true, nil
			}
		}
	}

	return false, nil
}

func updateWithRevert(
	ctx context.Context,
	dotfiles string,
	hadChanges bool,
	logger *telemetry.Logger,
) (string, error) {
	prePullHead, err := cmdexec.OutputWithLoggerAndEnv(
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
		slog.ErrorContext(ctx, "repository: updateWithRevert: rev-parse HEAD", "err", err)
		return "", fmt.Errorf("running git rev-parse HEAD: %w", err)
	}

	prePullHead = strings.TrimSpace(prePullHead)
	if err := cmdexec.RunWithLoggerAndEnv(
		ctx,
		logger,
		nil,
		"git",
		"-C",
		dotfiles,
		"merge",
		"--ff-only",
		"--no-overwrite-ignore",
		"origin/main",
	); err != nil {
		if hadChanges {
			if restoreErr := restoreStashedChanges(ctx, dotfiles, logger); restoreErr != nil {
				return prePullHead, fmt.Errorf(
					"fast-forward merge failed: %w; restoring local changes: %w",
					err,
					restoreErr,
				)
			}
		}

		return prePullHead, fmt.Errorf("fast-forward merge failed: %w", err)
	}

	return prePullHead, nil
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

func parsePulledLine(output string) (string, string) {
	for line := range strings.SplitSeq(output, "\n") {
		if after, ok := strings.CutPrefix(line, "pulled:"); ok {
			parts := strings.SplitN(after, ":", 2)
			if len(parts) == 2 {
				return strings.TrimSpace(parts[0]), strings.TrimSpace(parts[1])
			}

			return "", ""
		}
	}

	return "", ""
}
