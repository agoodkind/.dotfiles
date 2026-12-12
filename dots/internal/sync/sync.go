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
	RepairMode     bool
	QuickMode      bool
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

var commandLogger *telemetry.Logger

// Run executes the full dotfiles sync pipeline with the given options.
func Run(ctx context.Context, options Options) error {
	dotfiles := resolveDotfilesEnv()
	ctx = telemetry.WithRun(ctx)

	logger, logPath, err := openSyncLogger()
	if err != nil {
		return err
	}
	defer logger.Close()
	commandLogger = logger
	defer func() {
		commandLogger = nil
		runner.SetLogger(nil)
	}()
	runner.SetLogger(commandLogger)
	_ = os.Setenv(dotfilesLogEnvKey, logPath)

	notify := newNotifier(ctx, logger, logPath)
	worktreeLayout, isWorktree := forceWorktreeDryRun(ctx, dotfiles, &options, logger)

	lockFile, flockFdInt, err := acquireSyncLock(ctx, logger)
	if err != nil {
		return err
	}

	defer lockFile.Close()
	defer syscall.Flock(flockFdInt, syscall.LOCK_UN)

	failed := make([]string, 0)
	logger.InfoContext(ctx, "Dotfiles sync started")

	runStep := func(name string, critical bool, fn func(context.Context) error) error {
		done := logger.SectionContext(ctx, name)
		defer done()
		if options.DryRun {
			logger.InfoContext(ctx, "  dry-run: no changes applied")
			return nil
		}

		if err := fn(ctx); err != nil {
			if critical {
				logger.ErrorContextWithErr(ctx, "FATAL: "+name, err)
				notify("error", fmt.Sprintf("sync failed at %s: %v", name, err))

				return err
			}

			if options.StrictMode {
				logger.ErrorContextWithErr(ctx, "STRICT: "+name, err)
				notify("error", fmt.Sprintf("strict sync failed at %s: %v", name, err))

				return fmt.Errorf("strict sync failed at %s: %w", name, err)
			}

			logger.WarnContextWithErr(ctx, "WARN: "+name, err)
			notify("warn", "sync step failed (continued): "+name)
			failed = append(failed, name)
		}

		return nil
	}

	if err := runLinkSteps(options, dotfiles, logger, runStep); err != nil {
		return err
	}

	if err := runConfigSteps(options, dotfiles, logger, runStep); err != nil {
		return err
	}

	if err := runUpdateSteps(options, dotfiles, logger, runStep); err != nil {
		return err
	}

	if err := runCompilationSteps(dotfiles, logger, runStep); err != nil {
		return err
	}

	if len(failed) > 0 {
		msg := strings.Join(failed, ", ")
		notify("warn", "sync completed with non-critical failures: "+msg)
		logger.WarnContext(ctx, "Completed with non-critical failures: "+msg)
	}

	if isWorktree {
		notify(
			"info",
			"Dotfiles sync ran as a dry run from linked worktree "+worktreeLayout.Root+". Run sync from "+worktreeLayout.MainWorktree()+" to apply changes.",
		)
		logger.SuccessContext(ctx, "Dotfiles worktree dry run completed")

		return nil
	}

	logger.SuccessContext(ctx, "Dotfiles synced")

	return nil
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

func acquireSyncLock(ctx context.Context, logger *telemetry.Logger) (*os.File, int, error) {
	homeDir, err := os.UserHomeDir()
	if err != nil {
		return nil, 0, fmt.Errorf("resolving home directory: %w", err)
	}

	if err := os.MkdirAll(filepath.Clean(filepath.Join(homeDir, ".cache")), 0o755); err != nil {
		return nil, 0, fmt.Errorf("creating cache directory: %w", err)
	}

	lockPath := filepath.Join(homeDir, ".cache", "dotfiles_sync.flock")
	lockFile, err := os.OpenFile(filepath.Clean(lockPath), os.O_CREATE|os.O_RDWR, 0o666)
	if err != nil {
		return nil, 0, fmt.Errorf("opening sync lock file: %w", err)
	}

	flockFd := lockFile.Fd()
	if uint64(flockFd) > uint64(^uint(0)>>1) {
		_ = lockFile.Close()
		return nil, 0, fmt.Errorf("lock file descriptor %d exceeds int bounds", flockFd)
	}

	flockFdInt := int(flockFd)
	if err := syscall.Flock(flockFdInt, syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = lockFile.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			logger.WarnContext(ctx, "Another sync is running. This sync did not run.")
			return nil, 0, ErrSyncAlreadyRunning
		}

		logger.WarnContextWithErr(ctx, "flock acquire failed", err)
		slog.WarnContext(ctx, "flock acquire failed", "err", err)

		return nil, 0, fmt.Errorf("acquiring sync lock: %w", err)
	}

	return lockFile, flockFdInt, nil
}

type syncStep = func(string, bool, func(context.Context) error) error

func runLinkSteps(options Options, dotfiles string, logger *telemetry.Logger, step syncStep) error {
	if err := step(
		"Updating git repo",
		true,
		func(ctx context.Context) error {
			return repository.UpdateGitRepoSync(ctx, options.SkipGit, logger)
		},
	); err != nil {
		return err
	}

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

	if err := step(
		"Updating authorized keys",
		false,
		func(ctx context.Context) error {
			return workspace.UpdateAuthorizedKeys(ctx, options.SkipNetwork, logger)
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

	return nil
}

func runUpdateSteps(
	options Options,
	dotfiles string,
	logger *telemetry.Logger,
	step syncStep,
) error {
	if err := step(
		"Running OS setup",
		false,
		func(ctx context.Context) error {
			if options.QuickMode {
				return nil
			}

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
				},
			)
		},
	); err != nil {
		return err
	}

	if err := runZinitSteps(options, logger, step); err != nil {
		return err
	}

	if err := step(
		"Installing custom tools",
		false,
		func(ctx context.Context) error {
			if options.QuickMode || options.SkipNetwork {
				return nil
			}

			return tools.InstallCustomTools(ctx, dotfiles, options.StrictMode, logger)
		},
	); err != nil {
		return err
	}

	if err := step(
		"Updating Neovim plugins",
		false,
		func(ctx context.Context) error {
			if options.QuickMode || options.SkipNetwork {
				return nil
			}

			return workspace.UpdateNeovimPlugins(ctx, logger)
		},
	); err != nil {
		return err
	}

	if err := step(
		"Repair: cleaning up Homebrew",
		false,
		func(ctx context.Context) error {
			if !options.RepairMode {
				return nil
			}

			return workspace.CleanupHomebrewRepair(ctx, logger)
		},
	); err != nil {
		return err
	}

	if err := step(
		"Repair: cleaning up Neovim",
		false,
		func(ctx context.Context) error {
			if !options.RepairMode {
				return nil
			}

			return workspace.CleanupNeovimRepair(ctx, logger)
		},
	); err != nil {
		return err
	}

	return nil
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
	if err := step(
		"Installing zinit",
		false,
		func(ctx context.Context) error {
			onlyIfMissing := options.QuickMode || options.SkipNetwork

			return workspace.InstallZinit(ctx, onlyIfMissing, logger)
		},
	); err != nil {
		return err
	}

	return step(
		"Updating and compiling zinit plugins",
		false,
		func(ctx context.Context) error {
			if options.QuickMode || options.SkipNetwork {
				return nil
			}

			return workspace.UpdateZinitPlugins(ctx, logger)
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
