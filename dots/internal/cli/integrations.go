package cli

import (
	"errors"
	"slices"

	"github.com/spf13/cobra"

	cursor "goodkind.io/.dotfiles/internal/cursor/syncer"
	"goodkind.io/.dotfiles/internal/githook"
)

func newCursorCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "cursor-sync",
		Short: "Upload agent rules to Cursor",
		Args:  cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			return cursor.Upload()
		},
	}
}

var errMissingHook = errors.New("specify a Git hook or run dots git-hook --help")

func newGitHookCmd() *cobra.Command {
	const maxRebaseArgs = 2
	group := &cobra.Command{
		Use:   "git-hook",
		Short: "Run a Git hook",
		Args:  cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			return errMissingHook
		},
	}
	group.AddCommand(
		&cobra.Command{
			Use:   "reference-transaction <state>",
			Short: "Check proposed Git reference updates",
			Args:  cobra.ExactArgs(1),
			RunE: func(cmd *cobra.Command, args []string) error {
				return githook.ReferenceTransaction(cmd.Context(), args[0], cmd.InOrStdin())
			},
		},
		&cobra.Command{
			Use:   "pre-commit [args...]",
			Short: "Check a commit and run the repository hook",
			// The chained hook accepts its own flags.
			DisableFlagParsing: true,
			RunE: func(cmd *cobra.Command, args []string) error {
				if slices.Equal(args, []string{"--help"}) || slices.Equal(args, []string{"-h"}) {
					return cmd.Help()
				}

				return githook.PreCommit(cmd.Context(), args, cmd.InOrStdin(), cmd.ErrOrStderr())
			},
		},
		&cobra.Command{
			Use:   "pre-rebase [upstream] [branch]",
			Short: "Check whether Git may rebase this checkout",
			Args:  cobra.MaximumNArgs(maxRebaseArgs),
			RunE: func(cmd *cobra.Command, _ []string) error {
				return githook.PreRebase(cmd.Context())
			},
		},
	)

	return group
}
