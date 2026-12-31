// Package sync implements the top-level dotfiles sync orchestration.
package sync

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"goodkind.io/.dotfiles/internal/gitdir"
	"goodkind.io/.dotfiles/internal/runner"
	"goodkind.io/.dotfiles/internal/storage"
	"goodkind.io/.dotfiles/internal/sync/compilation"
	"goodkind.io/.dotfiles/internal/sync/corpus"
	"goodkind.io/.dotfiles/internal/sync/logrotate"
	"goodkind.io/.dotfiles/internal/sync/platform"
	"goodkind.io/.dotfiles/internal/sync/platform/debian"
	"goodkind.io/.dotfiles/internal/sync/platform/macos"
	"goodkind.io/.dotfiles/internal/sync/platform/toolchain"
	"goodkind.io/.dotfiles/internal/sync/repository"
	"goodkind.io/.dotfiles/internal/sync/tools"
	"goodkind.io/.dotfiles/internal/sync/workspace"
	"goodkind.io/.dotfiles/internal/telemetry"
	"goodkind.io/.dotfiles/internal/util"
)

// Options controls which phases and checks the sync pipeline performs.
type Options struct {
	Mode           Mode
	SkipGit        bool
	SkipNetwork    bool
	SkipCorpusSync bool
	SkipCursorSync bool
	DryRun         bool
	UseDefaults    bool
	StrictMode     bool
}

const (
	dotfilesEnvKey    = "DOTDOTFILES"
	dotfilesLogEnvKey = "DOTFILES_LOG"
)

// ErrSyncAlreadyRunning indicates that another process owns the sync lock.
var ErrSyncAlreadyRunning = errors.New("sync already running")

// Run executes a manual sync under the same lock as scheduled maintenance.
//
// Quick and standard syncs leave the weekly deadline unchanged.
//
// Example:
//
//	if err := sync.Run(ctx, options); err != nil {
//		return err
//	}
func Run(ctx context.Context, options Options) error {
	return run(ctx, options, nil)
}

type schedule func(context.Context) (Mode, string, error)

// RunScheduled chooses work after acquiring the sync lock.
//
// An empty revision tells sync to skip this run.
//
// Example:
//
//	if err := sync.RunScheduled(ctx, selectWork); err != nil {
//		return err
//	}
func RunScheduled(
	ctx context.Context,
	selectWork func(context.Context) (Mode, string, error),
) error {
	var options Options
	options.SkipGit = true
	options.SkipCursorSync = true
	options.UseDefaults = true
	options.Mode = Quick

	return run(ctx, options, selectWork)
}

func run(ctx context.Context, options Options, selectWork schedule) error {
	dotfiles := resolveDotfilesEnv()
	ctx = telemetry.WithRun(ctx)

	logger, logPath, err := openSyncLogger()
	if err != nil {
		return err
	}
	defer logger.Close()

	resume := os.Getenv(resumeEnv)
	if err := os.Unsetenv(resumeEnv); err != nil {
		slog.ErrorContext(ctx, "clearing sync revision", "err", err)

		return fmt.Errorf("clearing sync revision: %w", err)
	}

	lockFile, err := acquireSyncLock(ctx, logger, resume != "")
	if err != nil {
		return err
	}
	defer lockFile.Close()

	ctx = runner.WithLogger(ctx, logger)
	_ = os.Setenv(dotfilesLogEnvKey, logPath)

	notify := newNotifier(ctx, logger, logPath)
	layout, worktree := forceWorktreeDryRun(ctx, dotfiles, &options, logger)
	revision := resume
	if selectWork != nil && !options.DryRun {
		mode, selectedRevision, selectErr := selectWork(ctx)
		if selectErr != nil {
			return selectErr
		}

		if selectedRevision == "" {
			return nil
		}

		options.Mode = mode
		revision = selectedRevision
	}

	logger.InfoContext(ctx, "Dotfiles sync started")
	err = apply(ctx, options, dotfiles, logger, lockFile, revision, resume != "")
	if err != nil && onlyPackageFailures(err) {
		logger.WarnContextWithErr(ctx, "Sync completed with package failures", err)
		if selectWork != nil {
			return nil
		}

		return err
	}

	if err != nil {
		logger.ErrorContextWithErr(ctx, "Sync failed", err)
		if selectWork == nil && resume == "" {
			notify("error", "Sync failed: "+strings.ReplaceAll(err.Error(), "\n", ". "))
		}

		return err
	}

	if resume != "" {
		return nil
	}

	switch {
	case worktree:
		notify(
			"info",
			"Dotfiles sync ran as a dry run from linked worktree "+layout.WorktreePath()+
				". Run sync from "+layout.MainWorktree()+" to apply changes.",
		)
		logger.SuccessContext(ctx, "Dotfiles worktree dry run completed")
	case options.DryRun:
		logger.SuccessContext(ctx, "Dotfiles dry run completed")
	case options.Mode == Extensive && options.SkipNetwork:
		logger.InfoContext(ctx, "Skipped network updates. The weekly deadline has not changed.")
	default:
		logger.SuccessContext(ctx, "Dotfiles synced")
		if selectWork != nil {
			message := "Dotfiles updated in background"
			if options.Mode == Extensive {
				message = "Weekly maintenance completed"
			}

			notify("success", message)
		}
	}

	return nil
}

func execute(
	ctx context.Context,
	options Options,
	dotfiles string,
	logger *telemetry.Logger,
	steps func(Options, string, *telemetry.Logger, syncStep) error,
	revision string,
) error {
	var failures []error
	step := func(name string, critical bool, fn func(context.Context) error) error {
		if err := ctx.Err(); err != nil {
			slog.WarnContext(ctx, "sync cancelled", "err", err)

			return fmt.Errorf("sync cancelled: %w", err)
		}

		done := logger.SectionContext(ctx, name)
		defer done()
		if options.DryRun {
			logger.InfoContext(ctx, "  dry-run: no changes applied")
			return nil
		}

		if err := fn(ctx); err != nil {
			logger.WarnContextWithErr(ctx, name, err)
			failures = append(failures, fmt.Errorf("%s: %w", name, err))
			if critical || options.StrictMode {
				return errors.Join(failures...)
			}
		}

		return nil
	}
	if err := steps(options, dotfiles, logger, step); err != nil {
		return err
	}

	if err := errors.Join(append(failures, ctx.Err())...); err != nil {
		if options.Mode == Extensive && onlyPackageFailures(err) {
			// Preserve the weekly schedule without marking the revision successful.
			return errors.Join(err, recordCompletion(options, dotfiles, ""))
		}

		return err
	}

	if revision != "" && !options.DryRun && !options.SkipNetwork {
		if err := verifyRevision(ctx, dotfiles, revision); err != nil {
			return err
		}
	}

	return recordCompletion(options, dotfiles, revision)
}

// A joined error can include a package failure and an unrelated sync failure.
func onlyPackageFailures(err error) bool {
	var group interface{ Unwrap() []error }
	if !errors.As(err, &group) {
		return false
	}

	children := group.Unwrap()
	if len(children) == 0 {
		return false
	}

	if _, ok := group.(platform.PackageErrors); ok {
		return true
	}

	for _, child := range children {
		if !onlyPackageFailures(child) {
			return false
		}
	}

	return true
}

func runSteps(options Options, dotfiles string, logger *telemetry.Logger, step syncStep) error {
	if err := runLinkSteps(dotfiles, logger, step); err != nil {
		return err
	}

	if err := runConfigSteps(options, dotfiles, logger, step); err != nil {
		return err
	}

	if err := runUpdateSteps(options, dotfiles, logger, step); err != nil {
		return err
	}

	return runCompilationSteps(dotfiles, logger, step)
}

func forceWorktreeDryRun(
	ctx context.Context,
	dotfiles string,
	options *Options,
	logger *telemetry.Logger,
) (gitdir.Info, bool) {
	layout, isWorktree := gitdir.LinkedWorktree(ctx, dotfiles, logger)
	if !isWorktree {
		return layout, false
	}

	options.DryRun = true
	logger.InfoContext(
		ctx,
		"Sync from linked worktree forced to dry-run mode. Run sync from "+layout.MainWorktree()+" to apply changes.",
	)

	return layout, true
}

// newNotifier returns the function sync steps use to queue a notification for
// the next interactive login, mirroring warnings and errors into the log.
func newNotifier(
	ctx context.Context,
	logger *telemetry.Logger,
	logPath string,
) func(string, string) {
	return func(level string, message string) {
		if err := telemetry.Notify(level, message, logPath, telemetry.RunID(ctx)); err != nil {
			logger.WarnContextWithErr(ctx, "notification write failed", err)
		}

		if level == "warn" || level == "error" {
			logger.WarnContext(ctx, message)
		}
	}
}

func resolveDotfilesEnv() string {
	dotfiles := os.Getenv(dotfilesEnvKey)
	if dotfiles == "" {
		dotfiles = filepath.Join(os.Getenv("HOME"), ".dotfiles")
	}

	_ = os.Setenv(dotfilesEnvKey, dotfiles)
	repository.LoadOverrides()

	return dotfiles
}

func openSyncLogger() (*telemetry.Logger, string, error) {
	homeDir, err := os.UserHomeDir()
	if err != nil {
		slog.Error("sync: openSyncLogger: resolving home directory", "err", err)

		return nil, "", fmt.Errorf("resolving home directory: %w", err)
	}

	if err := os.MkdirAll(
		filepath.Clean(filepath.Join(homeDir, ".cache", "dotfiles")),
		0o755,
	); err != nil {
		slog.Error("sync: openSyncLogger: creating cache directory", "err", err)
		return nil, "", fmt.Errorf("creating dotfiles cache directory: %w", err)
	}

	logPath := os.Getenv(dotfilesLogEnvKey)
	if logPath == "" {
		logPath = filepath.Join(homeDir, ".cache", "dotfiles", "sync.log")
	}

	if err := util.MkdirAll(filepath.Dir(filepath.Clean(logPath)), 0o755); err != nil {
		slog.Error("sync: openSyncLogger: creating log directory", "err", err)
		return nil, "", fmt.Errorf("creating log directory: %w", err)
	}

	logger, err := telemetry.NewLogger(logPath)
	if err != nil {
		slog.Error("sync: openSyncLogger: creating logger", "err", err)
		return nil, "", fmt.Errorf("creating sync logger: %w", err)
	}

	return logger, logPath, nil
}

func acquireSyncLock(
	ctx context.Context,
	logger *telemetry.Logger,
	inherited bool,
) (*os.File, error) {
	homeDir, err := os.UserHomeDir()
	if err != nil {
		return nil, fmt.Errorf("resolving home directory: %w", err)
	}

	path := filepath.Join(homeDir, ".cache", "dotfiles_sync.flock")
	lockFile, err := openLock(path, inherited)
	if err != nil {
		slog.ErrorContext(ctx, "opening sync lock", "err", err)

		return nil, err
	}

	descriptor := lockFile.Fd()
	if uint64(descriptor) > uint64(^uint(0)>>1) {
		_ = lockFile.Close()
		return nil, errLockDescriptor
	}

	if err := syscall.Flock(int(descriptor), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = lockFile.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			logger.WarnContext(ctx, "Another sync is running. This sync did not run.")
			return nil, ErrSyncAlreadyRunning
		}

		logger.WarnContextWithErr(ctx, "flock acquire failed", err)
		slog.WarnContext(ctx, "flock acquire failed", "err", err)

		return nil, fmt.Errorf("acquiring sync lock: %w", err)
	}

	return lockFile, nil
}

type syncStep = func(string, bool, func(context.Context) error) error

func runLinkSteps(dotfiles string, logger *telemetry.Logger, step syncStep) error {
	if err := step(
		"Cleaning zinit completions",
		false,
		func(ctx context.Context) error {
			return workspace.CleanupZinitCompletions(ctx, logger)
		},
	); err != nil {
		return err
	}

	if err := step(
		"Linking dotfiles",
		false,
		func(ctx context.Context) error {
			return workspace.LinkDotfiles(ctx, dotfiles, logger)
		},
	); err != nil {
		return err
	}

	return nil
}

func runConfigSteps(
	options Options,
	dotfiles string,
	logger *telemetry.Logger,
	step syncStep,
) error {
	if err := step(
		"Syncing agent corpus",
		false,
		func(ctx context.Context) error {
			if options.SkipCorpusSync {
				logger.InfoContext(ctx, "  skipping agent corpus sync")
				return nil
			}

			return corpus.Sync(ctx, dotfiles, logger)
		},
	); err != nil {
		return err
	}

	if err := step(
		"Syncing Cursor User Rules",
		false,
		func(ctx context.Context) error {
			if options.SkipCursorSync {
				logger.InfoContext(ctx, "  skipping cursor user rules sync")
				return nil
			}

			return workspace.SyncCursorUserRules(ctx, dotfiles, logger)
		},
	); err != nil {
		return err
	}

	if err := step(
		"Checking git hooks path",
		false,
		func(ctx context.Context) error {
			return workspace.CheckGitHooksPath(ctx, dotfiles, logger)
		},
	); err != nil {
		return err
	}

	if err := step(
		"Syncing git hooks",
		false,
		func(ctx context.Context) error {
			return workspace.SyncGitHooks(ctx, dotfiles, logger)
		},
	); err != nil {
		return err
	}

	return step(
		"Configuring storage services",
		false,
		func(ctx context.Context) error {
			cfg, err := storage.Load("")
			if errors.Is(err, os.ErrNotExist) {
				logger.InfoContext(ctx, "  no XDG storage.toml present; skipping storage services")

				return nil
			}

			if err != nil {
				slog.ErrorContext(ctx, "sync: loading storage config", "err", err)

				return fmt.Errorf("load storage config: %w", err)
			}

			dotsBinary, err := os.Executable()
			if err != nil {
				slog.ErrorContext(ctx, "sync: resolving dots binary path", "err", err)

				return fmt.Errorf("resolve dots binary path: %w", err)
			}

			if err := storage.InstallServices(ctx, dotsBinary, cfg, options.DryRun); err != nil {
				slog.ErrorContext(ctx, "sync: installing storage services", "err", err)

				return fmt.Errorf("install storage services: %w", err)
			}

			return nil
		},
	)
}

func runUpdateSteps(
	options Options,
	dotfiles string,
	logger *telemetry.Logger,
	step syncStep,
) error {
	if options.Mode == Quick {
		return runZinitSteps(options, logger, step)
	}

	if err := step(
		"Running OS setup",
		false,
		func(ctx context.Context) error {
			hostSource := platform.NewRuntimeHostSource(platform.NewRealHostSourceDeps())
			sharedToolchain := toolchain.New(toolchain.NewRealDeps())
			installers := []platform.Installer{
				macos.New(macos.NewRealDeps(), sharedToolchain),
				debian.New(debian.NewRealDeps(), sharedToolchain),
			}

			return platform.RunInstall(
				ctx,
				hostSource,
				installers,
				platform.Request{
					Host: platform.Host{
						GOOS:         "",
						Distribution: platform.DistributionUnknown,
					},
					Logger:      logger,
					UseDefaults: options.UseDefaults,
					StrictMode:  options.StrictMode,
					Extensive:   options.Mode == Extensive,
					SkipNetwork: options.SkipNetwork,
				},
			)
		},
	); err != nil {
		return err
	}

	if err := runZinitSteps(options, logger, step); err != nil {
		return err
	}

	if options.SkipNetwork {
		logger.Info("Skipping online tool and plugin updates")
		return nil
	}

	if err := step(
		"Installing custom tools",
		false,
		func(ctx context.Context) error {
			return tools.InstallCustomTools(
				ctx,
				dotfiles,
				options.StrictMode,
				options.Mode == Extensive,
				logger,
			)
		},
	); err != nil {
		return err
	}

	if options.Mode != Extensive {
		return nil
	}

	if err := step(
		"Updating Neovim plugins",
		false,
		func(ctx context.Context) error {
			return workspace.UpdateNeovimPlugins(ctx, logger)
		},
	); err != nil {
		return err
	}

	return step(
		"Cleaning up Homebrew",
		false,
		func(ctx context.Context) error {
			return workspace.CleanupHomebrew(ctx, logger)
		},
	)
}

func runGlobalGitHooksStep(dotfiles string, logger *telemetry.Logger, step syncStep) error {
	return step(
		"Configuring global git hooks",
		false,
		func(ctx context.Context) error {
			toolchain.New(toolchain.NewRealDeps()).EnsureBootstrapPathEntries()

			return workspace.SyncGlobalGitHooks(ctx, dotfiles, logger)
		},
	)
}

func runZinitSteps(options Options, logger *telemetry.Logger, step syncStep) error {
	return step(
		"Maintaining Zinit",
		false,
		func(ctx context.Context) error {
			if options.SkipNetwork {
				logger.InfoContext(ctx, "Skipping Zinit network operations")
				return nil
			}

			if options.Mode == Quick {
				_, err := os.Stat(filepath.Join(util.ZinitDir(), "zinit.zsh"))
				if err == nil {
					logger.InfoContext(ctx, "Zinit is already installed")

					return nil
				}

				if !errors.Is(err, os.ErrNotExist) {
					slog.WarnContext(ctx, "checking Zinit", "err", err)

					return fmt.Errorf("checking Zinit: %w", err)
				}
			}

			if err := workspace.InstallZinit(ctx, options.Mode != Extensive, logger); err != nil {
				slog.WarnContext(ctx, "installing Zinit", "err", err)

				return fmt.Errorf("installing Zinit: %w", err)
			}

			if options.Mode == Extensive {
				return workspace.UpdateZinitPlugins(ctx, logger)
			}

			return nil
		},
	)
}

func runCompilationSteps(dotfiles string, logger *telemetry.Logger, step syncStep) error {
	if err := runGlobalGitHooksStep(dotfiles, logger, step); err != nil {
		return err
	}

	if err := step(
		"Compiling zsh files",
		false,
		func(ctx context.Context) error {
			return compilation.CompileZshFiles(ctx, dotfiles, logger)
		},
	); err != nil {
		return err
	}

	if err := step(
		"Rebuilding zcompdump",
		false,
		func(ctx context.Context) error {
			return compilation.RebuildZcompdump(ctx, dotfiles, logger)
		},
	); err != nil {
		return err
	}

	if err := step(
		"Rebuilding prefer cache",
		false,
		func(ctx context.Context) error {
			return compilation.RebuildPreferCache(ctx, dotfiles, logger)
		},
	); err != nil {
		return err
	}

	if err := step(
		"Creating hushlogin",
		false,
		func(ctx context.Context) error {
			return compilation.CreateHushLogin(ctx, logger)
		},
	); err != nil {
		return err
	}

	if err := step(
		"Rotating logs",
		false,
		func(ctx context.Context) error {
			return logrotate.Rotate(ctx, logrotate.DefaultRotationConfig(), logger)
		},
	); err != nil {
		return err
	}

	if err := step(
		"Pruning startup logs",
		false,
		func(ctx context.Context) error {
			return logrotate.PruneStartupLogs(ctx, logger)
		},
	); err != nil {
		return err
	}

	return nil
}
