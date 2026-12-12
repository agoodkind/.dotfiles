package cli

import (
	"fmt"
	"log/slog"

	"github.com/spf13/cobra"

	"goodkind.io/.dotfiles/internal/dispatch"
)

func newDispatchCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "dispatch [worker...]",
		Short: "Run enabled background workers",
		Args:  cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, workers []string) error {
			return dispatch.RunAndNotify(cmd.Context(), workers, cmd.ErrOrStderr())
		},
	}
}

func newRefreshCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "refresh-shell-caches",
		Short: "Refresh Zsh aliases and compiled scripts",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			workers := []string{"prefer-cache-rebuild", "zwc-recompile"}
			if err := dispatch.RunWorkers(cmd.Context(), workers); err != nil {
				slog.ErrorContext(cmd.Context(), "refreshing shell caches", "err", err)

				return fmt.Errorf("refreshing shell caches: %w", err)
			}

			return nil
		},
	}
}
