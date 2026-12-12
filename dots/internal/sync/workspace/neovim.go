package workspace

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"

	"goodkind.io/.dotfiles/internal/cmdexec"
	"goodkind.io/.dotfiles/internal/runner"
	"goodkind.io/.dotfiles/internal/sync/common"
	"goodkind.io/.dotfiles/internal/telemetry"
)

//go:embed update-neovim.lua
var neovimUpdateScript string

var errNeovimClone = errors.New("retry after the Neovim plugin download finishes")

// UpdateNeovimPlugins updates configured plugins and parsers.
//
// Extensive sync waits for Neovim to finish maintenance. If a clone marker
// exists, the caller gets its path and can retry after checking the download.
//
// Example:
//
//	if err := UpdateNeovimPlugins(ctx, logger); err != nil {
//		return err
//	}
func UpdateNeovimPlugins(ctx context.Context, logger *telemetry.Logger) error {
	if !runner.HasCommand("nvim") {
		common.InfoContext(ctx, logger, "Skipping Neovim maintenance because nvim is unavailable")

		return nil
	}

	// lazy.nvim can delete a partial clone when it starts another installation.
	lazyDir := filepath.Join(xdgDataDir(), "nvim", "lazy")
	entries, err := os.ReadDir(lazyDir)
	if err != nil && !os.IsNotExist(err) {
		slog.WarnContext(ctx, "checking Neovim downloads", "directory", lazyDir, "err", err)

		return fmt.Errorf("checking Neovim downloads in %s: %w", lazyDir, err)
	}

	for _, entry := range entries {
		if strings.HasSuffix(entry.Name(), ".cloning") {
			marker := filepath.Join(lazyDir, entry.Name())
			slog.WarnContext(ctx, "Neovim plugin download in progress", "marker", marker)

			return fmt.Errorf("check %s and %w", marker, errNeovimClone)
		}
	}

	// A successful script closes Neovim. If startup or the script fails, cquit
	// returns a nonzero status instead of waiting for interactive input.
	if err := cmdexec.RunWithLoggerAndEnv(
		ctx,
		logger,
		append(os.Environ(), "DOTFILES_NVIM_SYNC=1"),
		"nvim",
		"--headless",
		"-n",
		"-i",
		"NONE",
		"-c",
		"lua "+neovimUpdateScript,
		"-c",
		"cquit",
	); err != nil {
		slog.WarnContext(ctx, "updating Neovim plugins and parsers", "err", err)

		return fmt.Errorf("updating Neovim plugins and parsers: %w", err)
	}

	return nil
}
