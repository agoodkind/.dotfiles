package repository

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing/object"
)

// Limit the checkout to clean paths that the release actually changes.
// A reset without a path list would also discard unrelated local edits.
func fastForward(ctx context.Context, repo *git.Repository, current, target *object.Commit) error {
	if current.Hash == target.Hash {
		return nil
	}

	ancestor, err := current.IsAncestor(target)
	if err != nil {
		return fmt.Errorf("check release history: %w", err)
	}

	if !ancestor {
		return ErrReleasePending
	}

	worktree, err := repo.Worktree()
	if err != nil {
		return fmt.Errorf("open dotfiles checkout: %w", err)
	}

	paths, err := checkoutPaths(ctx, worktree, current, target)
	if err != nil {
		return fmt.Errorf("fast-forward merge failed: %w", err)
	}

	head, err := repo.Head()
	if err != nil {
		return fmt.Errorf("recheck dotfiles HEAD: %w", err)
	}

	if head.Hash() != current.Hash || !head.Name().IsBranch() {
		return fmt.Errorf("%w: checkout changed during the update", errUpdateBlocked)
	}

	options := &git.ResetOptions{Commit: target.Hash, Mode: git.SoftReset, Files: paths}
	if len(paths) > 0 {
		options.Mode = git.HardReset
	}

	if err := worktree.Reset(options); err != nil {
		slog.ErrorContext(ctx, "applying the dotfiles release", "err", err)

		return fmt.Errorf("apply dots release: %w", err)
	}

	return nil
}

func checkoutPaths(
	ctx context.Context,
	worktree *git.Worktree,
	current *object.Commit,
	target *object.Commit,
) ([]string, error) {
	before, err := current.Tree()
	if err != nil {
		return nil, fmt.Errorf("read current tree: %w", err)
	}

	after, err := target.Tree()
	if err != nil {
		return nil, fmt.Errorf("read release tree: %w", err)
	}

	changes, err := object.DiffTreeContext(ctx, before, after)
	if err != nil {
		return nil, fmt.Errorf("compare release files: %w", err)
	}

	status, err := worktree.Status()
	if err != nil {
		slog.WarnContext(ctx, "checking local dotfiles edits", "err", err)

		return nil, fmt.Errorf("check local edits: %w", err)
	}

	paths := make([]string, 0, len(changes))
	for _, change := range changes {
		path := change.From.Name
		if path == "" {
			path = change.To.Name
			// Status omits ignored files. Protect them from new tracked files.
			if _, err := worktree.Filesystem.Lstat(path); err == nil {
				return nil, fmt.Errorf("%w: local file %s exists", errUpdateBlocked, path)
			} else if !errors.Is(err, os.ErrNotExist) {
				return nil, fmt.Errorf("inspect %s: %w", path, err)
			}
		}

		if _, changed := status[path]; changed {
			return nil, fmt.Errorf("%w: local changes to %s", errUpdateBlocked, path)
		}

		paths = append(paths, path)
	}

	return paths, nil
}
