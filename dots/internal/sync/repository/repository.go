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

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/object"
	"goodkind.io/.dotfiles/internal/clock"
	"goodkind.io/.dotfiles/internal/gitdir"
	"goodkind.io/.dotfiles/internal/telemetry"
	"goodkind.io/go-makefile/selfupdate"
)

var (
	errUpdateBlocked = errors.New("cannot update dotfiles")
	errDiverged      = errors.New("reconcile local history with origin/main before updating")
)

const dotfilesEnvKey = "DOTDOTFILES"

// UpdateRepo fast-forwards the checkout to the latest signed dots release.
func UpdateRepo(
	ctx context.Context,
	dotfiles string,
	logger *telemetry.Logger,
) (bool, string, string, error) {
	return updateRepo(ctx, dotfiles, logger, selfupdate.InstallReleaseBinaries)
}

func updateRepo(
	ctx context.Context,
	dotfiles string,
	logger *telemetry.Logger,
	install installBinaries,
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

	repo, err := git.PlainOpen(dotfiles)
	if err != nil {
		return false, "", "", fmt.Errorf("open dotfiles: %w", err)
	}

	head, err := repo.Head()
	if err != nil {
		return false, "", "", fmt.Errorf("read dotfiles HEAD: %w", err)
	}

	if !head.Name().IsBranch() {
		return false, "", "", fmt.Errorf("%w: detached HEAD", errUpdateBlocked)
	}

	if err := checkCheckout(ctx, repo, dotfiles, logger); err != nil {
		return false, "", "", err
	}

	if err := updateRelease(ctx, repo, logger, head, install); err != nil {
		return false, "", "", err
	}

	updated, err := repo.Head()
	if err != nil {
		return false, "", "", fmt.Errorf("read updated HEAD: %w", err)
	}

	return head.Hash() != updated.Hash(), head.Hash().String(), updated.Hash().String(), nil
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

func checkCheckout(
	ctx context.Context,
	repo *git.Repository,
	root string,
	logger *telemetry.Logger,
) error {
	dir := filepath.Join(root, ".git")
	metadata, err := os.OpenRoot(filepath.Clean(dir))
	if err != nil {
		slog.WarnContext(ctx, "opening Git metadata", "err", err)

		return fmt.Errorf("open Git metadata: %w", err)
	}
	defer metadata.Close()

	for _, name := range []string{"MERGE_HEAD", "rebase-merge", "rebase-apply"} {
		if _, err := metadata.Stat(name); err == nil {
			return fmt.Errorf("%w: finish the merge or rebase first", errUpdateBlocked)
		} else if !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("inspect %s: %w", name, err)
		}
	}

	index, err := repo.Storer.Index()
	if err != nil {
		return fmt.Errorf("read dotfiles index: %w", err)
	}

	for _, entry := range index.Entries {
		if entry.Stage != 0 {
			return fmt.Errorf("%w: unmerged path %s", errUpdateBlocked, entry.Name)
		}
	}

	clearStaleGitLocks(
		ctx,
		gitdir.Info{Root: root, GitDir: dir, CommonDir: dir, IsWorktree: false},
		logger,
	)
	var options git.FetchOptions
	options.RemoteName = "origin"
	options.Prune = true
	options.Tags = git.AllTags
	if err := repo.FetchContext(ctx, &options); err != nil &&
		!errors.Is(err, git.NoErrAlreadyUpToDate) {
		slog.WarnContext(ctx, "fetching dotfiles", "err", err)
		return fmt.Errorf("fetch dotfiles: %w", err)
	}

	return nil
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

func checkHistory(
	ctx context.Context,
	logger *telemetry.Logger,
	local *object.Commit,
	remote *object.Commit,
) error {
	if local.Hash == remote.Hash {
		return nil
	}

	behind, err := local.IsAncestor(remote)
	if err != nil {
		slog.WarnContext(ctx, "comparing dotfiles commits", "err", err)

		return fmt.Errorf("compare dotfiles commits: %w", err)
	}

	if behind {
		return nil
	}

	ahead, err := remote.IsAncestor(local)
	if err != nil {
		return fmt.Errorf("check local commits: %w", err)
	}

	if !ahead {
		return errDiverged
	}

	count := 0
	commits := object.NewCommitPreorderIter(local, nil, []plumbing.Hash{remote.Hash})
	if err := commits.ForEach(func(*object.Commit) error {
		count++
		return nil
	}); err != nil {
		return fmt.Errorf("count unpushed commits: %w", err)
	}

	warnAhead(ctx, logger, count)

	return ErrReleasePending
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
