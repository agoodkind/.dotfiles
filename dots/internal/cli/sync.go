package cli

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/spf13/cobra"

	"goodkind.io/.dotfiles/internal/install"
	syncer "goodkind.io/.dotfiles/internal/sync"
	"goodkind.io/.dotfiles/internal/uninstall"
)

func newSyncCmd() *cobra.Command {
	cmd, options := newApplyCmd("sync", "Apply configuration and install missing tools", syncer.Run)
	cmd.Flags().BoolVar(
		&options.DryRun,
		"dry-run",
		false,
		"Show the steps without applying changes",
	)
	cmd.Flags().BoolVar(
		&options.SkipCursorSync,
		"skip-cursor-sync",
		false,
		"Skip Cursor user rules",
	)

	return cmd
}

func newInstallCmd() *cobra.Command {
	cmd, _ := newApplyCmd("install", "Set up dotfiles on this machine", install.Run)

	return cmd
}

func newApplyCmd(
	name string,
	summary string,
	apply func(context.Context, syncer.Options) error,
) (*cobra.Command, *syncer.Options) {
	var options syncer.Options
	var quick, extensive bool
	cmd := &cobra.Command{
		Use:   name,
		Short: summary,
		Args: cobra.MatchAll(
			cobra.NoArgs,
			func(cmd *cobra.Command, _ []string) error {
				mode, err := syncer.SelectMode(quick, extensive)
				if err != nil {
					slog.WarnContext(cmd.Context(), "invalid sync mode", "err", err)

					return fmt.Errorf("%s: %w", name, err)
				}

				options.Mode = mode

				return nil
			},
		),
		RunE: func(cmd *cobra.Command, _ []string) error {
			return apply(cmd.Context(), options)
		},
	}

	flags := cmd.Flags()
	flags.BoolVar(&quick, "quick", false, "Apply configuration without provisioning packages")
	flags.BoolVar(
		&extensive,
		"extensive",
		false,
		"Upgrade packages and plugins and run maintenance",
	)
	flags.BoolVar(&options.SkipGit, "skip-git", false, "Skip the repository update")
	flags.BoolVar(&options.SkipNetwork, "skip-network", false, "Skip network operations")
	flags.BoolVarP(
		&options.UseDefaults,
		"use-defaults",
		"d",
		false,
		"Use defaults without prompting",
	)
	flags.BoolVar(&options.StrictMode, "strict", false, "Stop at the first failed step")

	return cmd, &options
}

func newUninstallCmd() *cobra.Command {
	var purge bool
	cmd := &cobra.Command{
		Use:   "uninstall",
		Short: "Remove dotfiles after confirmation",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := uninstall.Run(cmd.Context(), purge); err != nil {
				slog.ErrorContext(cmd.Context(), "uninstall failed", "err", err)

				return fmt.Errorf("uninstall: %w", err)
			}

			return nil
		},
	}
	cmd.Flags().BoolVar(&purge, "purge-packages", false, "Also remove installed packages")

	return cmd
}

func newRecoveryCmd() *cobra.Command {
	return &cobra.Command{
		Use:    "recover-checkout",
		Hidden: true,
		Args:   cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := syncer.RecoverCheckout(cmd.Context()); err != nil {
				slog.ErrorContext(cmd.Context(), "checkout recovery failed", "err", err)

				return fmt.Errorf("recover checkout: %w", err)
			}

			return nil
		},
	}
}
