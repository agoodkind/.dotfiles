// Package util provides path and filesystem utility functions.
package util

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
)

const homeEnvKey = "HOME"

// ResolveConfigPath expands environment variables in value, substituting dotfiles
// for $DOTDOTFILES. It also supplies XDG base-directory defaults, so config may
// use $XDG_CACHE_HOME and friends and still resolve on hosts that do not set them
// (e.g. $XDG_CACHE_HOME falls back to $HOME/.cache, leaving paths unchanged there).
func ResolveConfigPath(value string, dotfiles string) string {
	if value == "" {
		return value
	}

	home := os.Getenv(homeEnvKey)
	xdgDefaults := map[string]string{
		"XDG_CACHE_HOME":  filepath.Join(home, ".cache"),
		"XDG_DATA_HOME":   filepath.Join(home, ".local", "share"),
		"XDG_STATE_HOME":  filepath.Join(home, ".local", "state"),
		"XDG_CONFIG_HOME": filepath.Join(home, ".config"),
	}

	return os.Expand(
		value,
		func(key string) string {
			if key == "DOTDOTFILES" {
				return dotfiles
			}

			if fallback, ok := xdgDefaults[key]; ok {
				if value := os.Getenv(key); value != "" {
					return value
				}

				return fallback
			}

			return os.Getenv(key)
		},
	)
}

// DotsBinaryPath returns the location where the updater installs dots.
//
// Example:
//
//	path, err := util.DotsBinaryPath(ctx)
//	if err != nil {
//		return err
//	}
func DotsBinaryPath(ctx context.Context) (string, error) {
	if path := os.Getenv("DOTS_BINARY"); path != "" {
		return path, nil
	}

	if dir := os.Getenv("DOTS_BINARY_DIR"); dir != "" {
		return filepath.Join(dir, "dots"), nil
	}

	if cache := os.Getenv("XDG_CACHE_HOME"); cache != "" {
		return filepath.Join(cache, "dots", "bin", "dots"), nil
	}

	home, err := os.UserHomeDir()
	if err != nil {
		slog.WarnContext(ctx, "cannot locate the dots cache", "err", err)

		return "", fmt.Errorf("locate the dots cache: %w", err)
	}

	return filepath.Join(home, ".cache", "dots", "bin", "dots"), nil
}

// ZinitDir returns the standalone Zinit checkout path.
//
// plugins.zsh sources zinit.zsh from this folder.
//
// Example:
//
//	zinitScript := filepath.Join(util.ZinitDir(), "zinit.zsh")
func ZinitDir() string {
	dataHome := os.Getenv("XDG_DATA_HOME")
	if dataHome == "" {
		dataHome = filepath.Join(os.Getenv(homeEnvKey), ".local", "share")
	}

	return filepath.Join(dataHome, "zinit", "zinit.git")
}

// MkdirAll creates dir and any missing parent directories through an [os.Root].
//
// Walking up to the nearest existing ancestor ensures missing subdirectories
// are created beneath a verified directory handle without traversing outside
// that ancestor.
//
// Example:
//
//	if err := util.MkdirAll(cacheDir, 0o755); err != nil {
//		return err
//	}
func MkdirAll(dir string, perm os.FileMode) error {
	absDir, err := filepath.Abs(filepath.Clean(dir))
	if err != nil {
		slog.Warn("util: resolving directory", "dir", dir, "err", err)

		return fmt.Errorf("resolving directory %s: %w", dir, err)
	}

	ancestor := absDir

	for {
		root, openErr := os.OpenRoot(ancestor)
		if openErr == nil {
			rel, relErr := filepath.Rel(ancestor, absDir)
			if relErr != nil {
				_ = root.Close()
				slog.Warn("util: computing relative directory", "dir", absDir, "err", relErr)

				return fmt.Errorf("computing relative directory for %s: %w", absDir, relErr)
			}

			var mkErr error
			if rel != "." {
				mkErr = root.MkdirAll(rel, perm)
			}

			_ = root.Close()
			if mkErr != nil {
				slog.Warn("util: creating directory", "dir", absDir, "err", mkErr)

				return fmt.Errorf("creating directory %s: %w", absDir, mkErr)
			}

			return nil
		}

		if !errors.Is(openErr, os.ErrNotExist) {
			slog.Warn("util: opening ancestor directory", "dir", ancestor, "err", openErr)

			return fmt.Errorf("opening ancestor directory %s: %w", ancestor, openErr)
		}

		parent := filepath.Dir(ancestor)
		if parent == ancestor {
			slog.Warn("util: opening filesystem root", "dir", ancestor, "err", openErr)

			return fmt.Errorf("opening filesystem root %s: %w", ancestor, openErr)
		}

		ancestor = parent
	}
}
