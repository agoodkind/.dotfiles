// Package zwc recompiles stale Zsh files during background dispatch.
package zwc

import (
	"context"
	"fmt"
	"log/slog"
	"path/filepath"

	"goodkind.io/.dotfiles/internal/sync/compilation"
	"goodkind.io/.dotfiles/internal/telemetry"
	"goodkind.io/.dotfiles/internal/util"
)

// Recompile refreshes dotfiles, plugins, and snippets.
func Recompile(ctx context.Context, dotfiles string, dispatchLogger *telemetry.Logger) error {
	zinitHome := filepath.Dir(util.ZinitDir())

	if err := compilation.CompileZshFiles(
		ctx,
		dotfiles,
		dispatchLogger,
		filepath.Join(zinitHome, "plugins"),
		filepath.Join(zinitHome, "snippets"),
	); err != nil {
		slog.WarnContext(ctx, "refreshing Zsh bytecode", "err", err)

		return fmt.Errorf("refreshing Zsh bytecode: %w", err)
	}

	return nil
}
