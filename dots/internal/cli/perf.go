package cli

import (
	"io"

	"github.com/spf13/cobra"

	"goodkind.io/.dotfiles/internal/perf"
)

func newPerfCmd() *cobra.Command {
	cmd := newPerfRecordCmd("perf", "Show Zsh startup timings", perf.Summary)
	cmd.AddCommand(
		newPerfRecordCmd("log", "Print the latest Zsh startup log as JSON", perf.Log),
		newPerfHistoryCmd(),
		&cobra.Command{
			Use:   "arm-zprof",
			Short: "Profile Zsh functions on the next startup",
			Args:  cobra.NoArgs,
			RunE: func(cmd *cobra.Command, _ []string) error {
				return perf.ArmZprof(cmd.OutOrStdout())
			},
		},
		&cobra.Command{
			Use:   "rebuild-path-cache",
			Short: "Refresh the macOS path_helper cache",
			Args:  cobra.NoArgs,
			RunE: func(cmd *cobra.Command, _ []string) error {
				return perf.RebuildPathCache(cmd.Context(), cmd.OutOrStdout())
			},
		},
		&cobra.Command{
			Use:   "help",
			Short: "Show help for the perf command",
			Args:  cobra.NoArgs,
			RunE: func(cmd *cobra.Command, _ []string) error {
				return cmd.Parent().Help()
			},
		},
	)

	return cmd
}

func newPerfRecordCmd(
	name string,
	summary string,
	report func(io.Writer, bool) error,
) *cobra.Command {
	var global bool
	cmd := &cobra.Command{
		Use:   name,
		Short: summary,
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return report(cmd.OutOrStdout(), global)
		},
	}
	cmd.Flags().BoolVar(&global, "global", false, "Use the newest log across all terminals")

	return cmd
}

func newPerfHistoryCmd() *cobra.Command {
	const defaultLimit = 50
	var options perf.HistoryOptions
	cmd := &cobra.Command{
		Use:   "history",
		Short: "List Zsh startup logs",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return perf.History(cmd.OutOrStdout(), options)
		},
	}
	flags := cmd.Flags()
	flags.BoolVar(&options.Slow, "slow", false, "Show only slow startups")
	flags.BoolVar(&options.All, "all", false, "Show all startup logs")
	flags.BoolVar(&options.JSON, "json", false, "Print logs as JSON")
	flags.IntVar(&options.Last, "last", defaultLimit, "Limit the number of recent logs")

	return cmd
}
