// Package cli implements command dispatch for the dots command-line tool.
package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	cursorSync "goodkind.io/.dotfiles/internal/cursor/syncer"
	dispatcher "goodkind.io/.dotfiles/internal/dispatch"
	"goodkind.io/.dotfiles/internal/githook"
	installer "goodkind.io/.dotfiles/internal/install"
	perfcmd "goodkind.io/.dotfiles/internal/perf"
	syncer "goodkind.io/.dotfiles/internal/sync"
	"goodkind.io/.dotfiles/internal/sync/compilation"
	"goodkind.io/.dotfiles/internal/sync/corpus"
	"goodkind.io/.dotfiles/internal/telemetry"
	uninstaller "goodkind.io/.dotfiles/internal/uninstall"
)

type subcommand string

const (
	homeEnvKey        = "HOME"
	dotfilesEnvKey    = "DOTDOTFILES"
	dotfilesLogEnvKey = "DOTFILES_LOG"

	exitOK       = 0
	exitError    = 1
	exitUsage    = 2
	exitSyncBusy = 75

	cmdSync               subcommand = "sync"
	cmdDispatch           subcommand = "dispatch"
	cmdPerf               subcommand = "perf"
	cmdRefreshShellCaches subcommand = "refresh-shell-caches"
	cmdCursorSync         subcommand = "cursor-sync"
	cmdInstall            subcommand = "install"
	cmdUninstall          subcommand = "uninstall"
	cmdGitHook            subcommand = "git-hook"
	cmdVersion            subcommand = "version"
	cmdHelp               subcommand = "help"
	cmdHelpShort          subcommand = "-h"
	cmdHelpLong           subcommand = "--help"
)

var appLogger *telemetry.Logger

// Main runs the dots CLI using the process command-line arguments.
//
// The command entry point forwards the returned exit code to [os.Exit].
//
// Example:
//
//	exitCode := cli.Main()
//	fmt.Println(exitCode) // 0
func Main() int {
	return Run(os.Args[1:])
}

// Run dispatches a dots subcommand and returns the process exit status.
//
// It opens the configured log file, routes args to the matching subcommand,
// and returns 0 on success, 1 on runtime errors, or 2 on usage errors.
// A manual sync returns 75 when another process owns the sync lock.
//
// Example:
//
//	exitCode := cli.Run([]string{"version"})
//	fmt.Println(exitCode) // 0
func Run(args []string) int {
	if len(args) > 0 && args[0] == "lock-busy" {
		return runLockBusy(args[1:])
	}

	logPath := os.Getenv(dotfilesLogEnvKey)
	if logPath == "" {
		logPath = filepath.Join(os.Getenv(homeEnvKey), ".cache", "dotfiles", "dots.log")
	}

	logger, err := telemetry.NewLogger(logPath)
	if err != nil {
		return exitError
	}

	appLogger = logger
	defer logger.Close()
	defer func() {
		appLogger = nil
	}()

	if len(args) == 0 {
		printUsage()

		return exitUsage
	}

	switch subcommand(args[0]) {
	case cmdSync:
		return runSync(args[1:])
	case cmdDispatch:
		return runDispatch(args[1:], logPath)
	case cmdPerf:
		return runPerf(args[1:])
	case cmdRefreshShellCaches:
		return runRefreshShellCaches(args[1:])
	case cmdCursorSync:
		return runCursorSync(args[1:])
	case cmdInstall:
		return runInstall(args[1:])
	case cmdUninstall:
		return runUninstall(args[1:])
	case cmdGitHook:
		return runGitHook(args[1:])
	case cmdVersion:
		logInfo("dots 0.1.0")

		return exitOK
	case cmdHelp, cmdHelpShort, cmdHelpLong:
		printUsage()

		return exitOK
	default:
		logWarn("unknown command: " + args[0])
		printUsage()

		return exitUsage
	}
}

func isHelpArg(arg string) bool {
	return subcommand(arg) == cmdHelpShort || subcommand(arg) == cmdHelpLong
}

func runSync(args []string) int {
	if slices.ContainsFunc(args, isHelpArg) {
		logInfo("Usage:")
		logInfo(
			"  dots sync [--quick | --extensive] [--skip-git] [--skip-network] " +
				"[--skip-cursor-sync] [--dry-run] [--use-defaults] [--strict]",
		)

		logInfo("Default sync installs missing tools. Quick sync applies configuration only.")
		logInfo("Extensive sync also upgrades packages and plugins and runs cleanup.")

		return exitOK
	}

	flagSet := flag.NewFlagSet("sync", flag.ContinueOnError)
	flagSet.SetOutput(io.Discard)
	extensive := flagSet.Bool("extensive", false, "upgrade packages and plugins and clean up")
	quickMode := flagSet.Bool("quick", false, "skip heavy network steps")
	skipGit := flagSet.Bool("skip-git", false, "skip repository sync step")
	skipNetwork := flagSet.Bool("skip-network", false, "skip networked operations")
	skipCursorSync := flagSet.Bool("skip-cursor-sync", false, "skip cursor rule syncing")
	dryRun := flagSet.Bool("dry-run", false, "run through sync steps without applying changes")
	useDefaults := flagSet.Bool("use-defaults", false, "use non-interactive installer defaults")
	strictMode := flagSet.Bool("strict", false, "fail on non-critical sync step failures")

	err := flagSet.Parse(args)
	if err != nil {
		logWarn(err.Error())
		printUsage()

		return exitUsage
	}

	mode, err := syncer.SelectMode(*quickMode, *extensive)
	if err != nil {
		logWarn(err.Error())

		return exitUsage
	}

	err = syncer.Run(
		context.Background(),
		syncer.Options{
			Mode:           mode,
			SkipGit:        *skipGit,
			SkipNetwork:    *skipNetwork,
			SkipCorpusSync: false,
			SkipCursorSync: *skipCursorSync,
			DryRun:         *dryRun,
			UseDefaults:    *useDefaults,
			StrictMode:     *strictMode,
		},
	)
	if errors.Is(err, syncer.ErrSyncAlreadyRunning) {
		return exitSyncBusy
	}

	if err != nil {
		logError("sync failed", err)

		return exitError
	}

	return exitOK
}

func runDispatch(args []string, logPath string) int {
	if slices.ContainsFunc(args, isHelpArg) {
		logInfo("Usage: dots dispatch [worker...]")

		return exitOK
	}

	ctx := telemetry.WithRun(context.Background())
	if err := dispatcher.RunWorkers(ctx, args); err != nil {
		appLogger.ErrorContextWithErr(ctx, "dispatch failed", err)
		message := "Background dispatch failed: " + strings.Join(strings.Fields(err.Error()), " ")
		if notifyErr := telemetry.Notify(
			"error",
			message,
			logPath,
			telemetry.RunID(ctx),
		); notifyErr != nil {
			logError("could not queue dispatch notification", notifyErr)
		} else if os.Getenv("DOTFILES_BACKGROUND_DISPATCH") == "1" {
			// Zsh reports bootstrap failures only if dispatch did not queue a notice.
			fmt.Fprintln(os.Stderr, "dots: dispatch notification queued")
		}

		return exitError
	}

	return exitOK
}

func runPerf(args []string) int {
	err := perfcmd.Run(args)
	if err != nil {
		logError("perf failed", err)

		return exitError
	}

	return exitOK
}

func runRefreshShellCaches(args []string) int {
	if slices.ContainsFunc(args, isHelpArg) {
		logInfo("Usage: dots refresh-shell-caches")

		return exitOK
	}

	if len(args) > 0 {
		logWarn("refresh-shell-caches does not accept arguments")

		return exitUsage
	}

	err := dispatcher.RunWorkers(
		context.Background(),
		[]string{"prefer-cache-rebuild", "zwc-recompile"},
	)
	if err != nil {
		logError("refresh-shell-caches failed", err)

		return exitError
	}

	return exitOK
}

func runCursorSync(args []string) int {
	if slices.ContainsFunc(args, isHelpArg) {
		logInfo("Usage: dots cursor-sync")

		return exitOK
	}

	dotfiles := os.Getenv(dotfilesEnvKey)
	if dotfiles == "" {
		dotfiles = filepath.Join(os.Getenv(homeEnvKey), ".dotfiles")
	}

	sourceSet, err := corpus.LoadSourceSet(dotfiles)
	if err != nil {
		logError("loading corpus for cursor upload", err)

		return exitError
	}

	style := compilation.RuleRenderStyle{SkillsRelDir: "../skills", Harness: "cursor"}
	rules, err := compilation.RenderRulesForUploadFromSourceSet(sourceSet, style)
	if err != nil {
		logError("rendering corpus rules for cursor upload", err)

		return exitError
	}

	err = cursorSync.Run(rules)
	if err != nil {
		logError("cursor sync failed", err)

		return exitError
	}

	return exitOK
}

func runInstall(args []string) int {
	err := installer.Run(context.Background(), args...)
	if err != nil {
		logError("install failed", err)

		return exitError
	}

	return exitOK
}

func runUninstall(args []string) int {
	err := uninstaller.Run(context.Background(), args...)
	if err != nil {
		logError("uninstall failed", err)

		return exitError
	}

	return exitOK
}

func runGitHook(args []string) int {
	if slices.ContainsFunc(args, isHelpArg) {
		logInfo("Usage: dots git-hook {reference-transaction|pre-commit|pre-rebase} [args]")

		return exitOK
	}

	err := githook.Run(context.Background(), args, os.Stdin, os.Stderr)
	if err == nil {
		return exitOK
	}

	if errors.Is(err, githook.ErrUsage) {
		return exitUsage
	}

	if _, isRefusal := errors.AsType[*githook.RefusalError](err); isRefusal {
		return exitError
	}

	logError("git-hook failed", err)

	return exitError
}

func printUsage() {
	logInfo("Usage:")
	logInfo(
		"  dots sync [--quick | --extensive] [--skip-git] [--skip-network] " +
			"[--skip-cursor-sync] [--dry-run] [--use-defaults] [--strict]",
	)
	logInfo("  dots dispatch [worker...]")
	logInfo("  dots lock-busy {install|dispatch}")
	logInfo("  dots perf [log|history|arm-zprof|rebuild-path-cache]")
	logInfo("  dots refresh-shell-caches")
	logInfo("  dots cursor-sync")
	logInfo(
		"  dots install [--use-defaults] [--quick | --extensive] [--skip-git] " +
			"[--skip-network] [--strict]",
	)
	logInfo("  dots uninstall [--purge-packages]")
	logInfo("  dots git-hook {reference-transaction|pre-commit|pre-rebase} [args]")
	logInfo("  dots version")
}

func logInfo(message string) {
	if appLogger != nil {
		appLogger.Info(message)
	}
}

func logWarn(message string) {
	if appLogger != nil {
		appLogger.Warn(message)
	}
}

func logError(message string, err error) {
	if appLogger != nil {
		appLogger.ErrorWithErr(message, err)
	}
}
