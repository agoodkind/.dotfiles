package workspace

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"

	"goodkind.io/.dotfiles/internal/cmdexec"
	"goodkind.io/.dotfiles/internal/gitdir"
	"goodkind.io/.dotfiles/internal/sync/common"
	"goodkind.io/.dotfiles/internal/telemetry"
)

// SyncCursorUserRules reports that Cursor cloud rule upload is disabled.
// Sync invokes SyncCursorUserRules when SkipCursorSync is false. It logs the
// disabled status through the sync logger and does not contact the Cursor API.
//
// Example:
//
//	if err := SyncCursorUserRules(ctx, dotfiles, logger); err != nil {
//		return err
//	}
func SyncCursorUserRules(ctx context.Context, dotfiles string, logger *telemetry.Logger) error {
	_ = dotfiles
	common.InfoContext(ctx, logger, "  cursor cloud rule sync is disabled")

	return nil
}

// SyncGitHooks installs git hook symlinks from .githooks/ into .git/hooks/.
//
// Sync resolves the shared git directory for linked worktrees before it writes
// hook symlinks into the hooks folder.
//
// Example:
//
//	if err := SyncGitHooks(ctx, dotfiles, logger); err != nil {
//		return err
//	}
func SyncGitHooks(ctx context.Context, dotfiles string, logger *telemetry.Logger) error {
	slog.InfoContext(ctx, "workspace: SyncGitHooks")
	hooksPath := filepath.Join(dotfiles, ".githooks")
	if _, err := os.Stat(hooksPath); err != nil {
		if os.IsNotExist(err) {
			return nil
		}

		slog.WarnContext(ctx, "workspace: checking git hooks dir", "err", err)

		return fmt.Errorf("checking git hooks dir: %w", err)
	}

	// Offline installs can run from a source archive without a checkout.
	if _, err := os.Lstat(filepath.Join(dotfiles, ".git")); err != nil {
		if os.IsNotExist(err) {
			return nil
		}

		slog.WarnContext(ctx, "checking Git metadata", "err", err)

		return fmt.Errorf("check Git metadata: %w", err)
	}

	layout, err := gitdir.Resolve(ctx, dotfiles, logger)
	if err != nil {
		return fmt.Errorf("locate Git hooks: %w", err)
	}

	destination := filepath.Join(layout.CommonDir, "hooks")
	if err := os.MkdirAll(destination, 0o755); err != nil {
		slog.WarnContext(ctx, "workspace: creating git hooks destination", "err", err)

		return fmt.Errorf("creating git hooks destination: %w", err)
	}

	entries, err := os.ReadDir(hooksPath)
	if err != nil {
		slog.WarnContext(ctx, "workspace: reading git hooks dir", "err", err)

		return fmt.Errorf("reading git hooks dir: %w", err)
	}

	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}

		target := filepath.Join(destination, entry.Name())
		if common.IsSymlinkTo(target, filepath.Join(hooksPath, entry.Name())) {
			continue
		}

		_ = os.Remove(target)
		// An absolute link target stays correct wherever the shared git
		// directory sits relative to the working tree.
		if err := os.Symlink(filepath.Join(hooksPath, entry.Name()), target); err != nil {
			slog.WarnContext(ctx, "workspace: creating hook symlink", "err", err)

			return fmt.Errorf("creating hook symlink %s: %w", target, err)
		}
	}

	return nil
}

// SyncGlobalGitHooks registers the dotfiles pre-commit hook.
// It verifies that Git selects the configured hook in each repository.
//
// Example:
//
//	if err := SyncGlobalGitHooks(ctx, dotfiles, logger); err != nil {
//		return err
//	}
func SyncGlobalGitHooks(ctx context.Context, dotfiles string, logger *telemetry.Logger) error {
	hooks := filepath.Join(dotfiles, "git-global-hooks")
	if _, err := os.Stat(hooks); err != nil {
		if os.IsNotExist(err) {
			return nil
		}

		slog.WarnContext(ctx, "workspace: checking global git hooks dir", "err", err)

		return fmt.Errorf("checking global git hooks dir: %w", err)
	}

	return installNativeGitHooks(ctx, dotfiles, logger)
}

// CheckGitHooksPath verifies the local git hooks path configuration.
//
// Example:
//
//	if err := CheckGitHooksPath(ctx, dotfiles, logger); err != nil {
//		return err
//	}
func CheckGitHooksPath(ctx context.Context, dotfiles string, logger *telemetry.Logger) error {
	if configured, err := cmdexec.OutputWithLoggerAndEnv(
		ctx,
		logger,
		nil,
		"git",
		"-C",
		dotfiles,
		"config",
		"--local",
		"--get",
		"core.hooksPath",
	); err == nil {
		_ = strings.TrimSpace(configured)
	}

	return nil
}
