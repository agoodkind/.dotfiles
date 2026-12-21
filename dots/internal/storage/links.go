package storage

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
)

var (
	errNoMountedCandidate = errors.New("no configured build-root volume is mounted")
	errMissingLinkPath    = errors.New("build_root.link_path is empty")
)

// SyncLinks points build_root.link_path at the first mounted candidate root.
//
// SyncLinks creates each configured subdirectory inside the chosen target
// before swapping the symlink atomically.
//
// Example:
//
//	target, err := storage.SyncLinks(ctx, cfg)
//	if err != nil {
//	    return err
//	}
//	fmt.Println(target)
func SyncLinks(ctx context.Context, cfg Config) (string, error) {
	if cfg.BuildRoot.LinkPath == "" {
		slog.ErrorContext(ctx, "storage: SyncLinks: missing link_path", "err", errMissingLinkPath)

		return "", errMissingLinkPath
	}

	targetRoot, err := selectMountedCandidate(cfg.BuildRoot.Candidates)
	if err != nil {
		slog.ErrorContext(ctx, "storage: SyncLinks: selecting candidate", "err", err)

		return "", err
	}

	if err := ensureSubdirs(ctx, targetRoot, cfg.BuildRoot.Subdirs); err != nil {
		return "", err
	}

	if err := replaceSymlinkAtomically(ctx, cfg.BuildRoot.LinkPath, targetRoot); err != nil {
		return "", err
	}

	return targetRoot, nil
}

func selectMountedCandidate(candidates []BuildCandidate) (string, error) {
	for _, candidate := range candidates {
		info, err := os.Stat(candidate.Volume)
		if err != nil || !info.IsDir() {
			continue
		}

		return candidate.Root, nil
	}

	return "", errNoMountedCandidate
}

func ensureSubdirs(ctx context.Context, targetRoot string, subdirs []string) error {
	for _, subdir := range subdirs {
		dirPath := filepath.Join(targetRoot, subdir)
		if err := os.MkdirAll(dirPath, 0o755); err != nil {
			slog.ErrorContext(
				ctx,
				"storage: ensureSubdirs: creating dir",
				"path",
				dirPath,
				"err",
				err,
			)

			return fmt.Errorf("create build cache dir %s: %w", dirPath, err)
		}
	}

	return nil
}

func replaceSymlinkAtomically(ctx context.Context, linkPath string, target string) error {
	parentDir := filepath.Dir(linkPath)
	if err := os.MkdirAll(parentDir, 0o755); err != nil {
		slog.ErrorContext(
			ctx,
			"storage: replaceSymlink: creating parent",
			"dir",
			parentDir,
			"err",
			err,
		)

		return fmt.Errorf("create symlink parent %s: %w", parentDir, err)
	}

	existingTarget, err := os.Readlink(linkPath)
	if err == nil && existingTarget == target {
		return nil
	}

	tempLink := fmt.Sprintf("%s.tmp.%d", linkPath, os.Getpid())
	_ = os.Remove(tempLink)

	if err := os.Symlink(target, tempLink); err != nil {
		slog.ErrorContext(
			ctx,
			"storage: replaceSymlink: creating temp symlink",
			"path",
			tempLink,
			"err",
			err,
		)

		return fmt.Errorf("create temp symlink %s: %w", tempLink, err)
	}

	if err := os.Rename(tempLink, linkPath); err != nil {
		_ = os.Remove(tempLink)
		slog.ErrorContext(
			ctx,
			"storage: replaceSymlink: renaming symlink",
			"path",
			linkPath,
			"err",
			err,
		)

		return fmt.Errorf("replace symlink %s: %w", linkPath, err)
	}

	return nil
}
