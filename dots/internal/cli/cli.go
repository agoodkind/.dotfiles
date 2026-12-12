// Package cli builds the dots command tree.
package cli

import (
	"errors"
	"fmt"
	"os"

	"github.com/spf13/cobra"

	syncer "goodkind.io/.dotfiles/internal/sync"
	"goodkind.io/.dotfiles/internal/telemetry"
)

const (
	homeEnvKey   = "HOME"
	version      = "0.1.0"
	exitOK       = 0
	exitError    = 1
	exitUsage    = 2
	exitSyncBusy = 75
)

// Main runs dots with the process arguments.
//
// The executable returns this status to the shell.
//
// Example:
//
//	os.Exit(cli.Main())
func Main() int {
	telemetry.ConfigureDefaultSlogFromEnv()

	return Run(os.Args[1:])
}

// Run executes one dots command.
//
// Usage errors return 2. A busy sync returns 75.
//
// Example:
//
//	os.Exit(cli.Run([]string{"sync", "--dry-run"}))
func Run(args []string) int {
	root := newRoot()
	if len(args) == 0 {
		_ = root.Help()

		return exitUsage
	}

	// Cobra checks flags and positional arguments before this hook.
	status := exitUsage
	root.PersistentPreRun = func(*cobra.Command, []string) {
		status = exitError
	}
	root.SetArgs(args)
	cmd, err := root.ExecuteC()
	switch {
	case err == nil:
		return exitOK
	case errors.Is(err, syncer.ErrSyncAlreadyRunning):
		return exitSyncBusy
	case errors.Is(err, errMissingHook):
		status = exitUsage
	case errors.Is(err, errLockFree):
		return exitError
	}

	fmt.Fprintln(root.ErrOrStderr(), err)
	if cmd.Name() == "lock-busy" {
		return exitUsage
	}

	return status
}

func newRoot() *cobra.Command {
	root := &cobra.Command{
		Use:           "dots",
		Short:         "Manage dotfiles and shell maintenance",
		Version:       version,
		Args:          cobra.NoArgs,
		SilenceErrors: true,
		SilenceUsage:  true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return cmd.Help()
		},
	}
	root.SetIn(os.Stdin)
	root.SetOut(os.Stdout)
	root.SetErr(os.Stderr)
	root.CompletionOptions.DisableDefaultCmd = true
	root.AddCommand(
		newSyncCmd(),
		newInstallCmd(),
		newUninstallCmd(),
		newDispatchCmd(),
		newRefreshCmd(),
		newCursorCmd(),
		newLockCmd(),
		newPerfCmd(),
		newGitHookCmd(),
		newRecoveryCmd(),
		&cobra.Command{
			Use:   "version",
			Short: "Print the dots version",
			Args:  cobra.NoArgs,
			Run: func(cmd *cobra.Command, _ []string) {
				cmd.Println("dots", version)
			},
		},
	)

	return root
}
