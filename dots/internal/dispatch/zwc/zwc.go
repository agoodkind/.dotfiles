// Package zwc implements recompilation of stale zsh compiled (.zwc) files.
package zwc

import (
	"context"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"

	"goodkind.io/.dotfiles/internal/cmdexec"
	"goodkind.io/.dotfiles/internal/runner"
	"goodkind.io/.dotfiles/internal/telemetry"
	"goodkind.io/.dotfiles/internal/util"
)

// Recompile recompiles stale .zsh files to .zwc byte-code in the dotfiles directories.
func Recompile(ctx context.Context, dotfiles string, dispatchLogger *telemetry.Logger) error {
	if !runner.HasCommand("zsh") {
		return nil
	}

	homeDir, err := os.UserHomeDir()
	if err != nil {
		slog.WarnContext(ctx, "zwc: resolving home directory", "err", err)

		return fmt.Errorf("resolving home directory: %w", err)
	}

	dirs := []string{
		filepath.Join(dotfiles, "zshrc"),
		util.ZinitDir(),
		filepath.Join(dotfiles, "home"),
		filepath.Join(dotfiles, "bin"),
		filepath.Join(homeDir, ".local", "share", "zinit", "plugins"),
		filepath.Join(homeDir, ".local", "share", "zinit", "snippets"),
	}
	compiled := 0

	for _, dir := range dirs {
		root, openErr := os.OpenRoot(filepath.Clean(dir))
		if openErr != nil {
			continue
		}

		_ = fs.WalkDir(
			root.FS(),
			".",
			func(relPath string, entry fs.DirEntry, walkErr error) error {
				if walkErr != nil {
					return walkErr
				}

				if entry.IsDir() {
					return nil
				}

				path := filepath.Join(dir, filepath.FromSlash(relPath))
				if !strings.HasSuffix(path, ".zsh") && filepath.Base(path) != ".zshrc" {
					return nil
				}

				if needsCompile(path) {
					_, err := cmdexec.OutputWithLogger(
						ctx,
						dispatchLogger,
						"zsh",
						"-c",
						fmt.Sprintf("zcompile %q", path),
					)
					if err == nil {
						compiled++
					}
				}

				return nil
			},
		)
		_ = root.Close()
	}

	dispatchLogger.InfoContext(ctx, fmt.Sprintf("compiled %d file(s)", compiled))

	return nil
}

func needsCompile(path string) bool {
	sourceInfo, err := os.Stat(path)
	if err != nil {
		return false
	}

	compiledInfo, err := os.Stat(path + ".zwc")
	if err != nil {
		return true
	}

	return sourceInfo.ModTime().After(compiledInfo.ModTime())
}
