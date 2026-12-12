// Package dispatch implements the background dispatch runner for dotfiles maintenance.
package dispatch

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"goodkind.io/.dotfiles/internal/catalog"
	"goodkind.io/.dotfiles/internal/dispatch/pathcache"
	"goodkind.io/.dotfiles/internal/dispatch/prefercache"
	"goodkind.io/.dotfiles/internal/dispatch/sshkey"
	"goodkind.io/.dotfiles/internal/dispatch/updater"
	"goodkind.io/.dotfiles/internal/dispatch/zwc"
	"goodkind.io/.dotfiles/internal/runner"
	"goodkind.io/.dotfiles/internal/telemetry"
	"goodkind.io/.dotfiles/internal/util"
)

type workerEntry struct {
	name string
	run  func(context.Context, string) error
}

type workerOutcome struct {
	name string
	err  error
}

const homeEnvKey = "HOME"

var (
	errUnknownWorker     = errors.New("unknown worker in dispatch.toml")
	errUnavailableWorker = errors.New("unknown or disabled worker")
	errDuplicateWorker   = errors.New("duplicate worker in dispatch.toml")
)

func invalidWorker(ctx context.Context, name string, reason error) error {
	slog.ErrorContext(ctx, "checking worker", "worker", name, "err", reason)

	return fmt.Errorf("%w: %q", reason, name)
}

func buildWorkersFromConfig(
	ctx context.Context,
	statusDir string,
	cfg *catalog.DispatchConfig,
	logger *telemetry.Logger,
	requested []string,
) ([]workerEntry, error) {
	handlers := map[string]func(context.Context, string) error{
		"updater": func(ctx context.Context, dotfiles string) error {
			return updater.Run(
				ctx,
				dotfiles,
				statusDir,
				util.ResolveConfigPath(cfg.WeeklyUpdateMarker, dotfiles),
				cfg.WeeklyUpdateHours,
				logger,
			)
		},
		"prefer-cache-rebuild": func(ctx context.Context, dotfiles string) error {
			return prefercache.Rebuild(ctx, dotfiles, false, logger)
		},
		"path-cache-rebuild": func(ctx context.Context, _ string) error {
			return pathcache.Rebuild(ctx, logger)
		},
		"zwc-recompile": func(ctx context.Context, dotfiles string) error {
			return zwc.Recompile(ctx, dotfiles, logger)
		},
		"ssh-key-load-mac": func(ctx context.Context, _ string) error {
			return sshkey.Load(ctx, logger)
		},
	}

	enabled := make(map[string]bool, len(cfg.Workers))

	workers := make([]workerEntry, 0, len(cfg.Workers))
	for _, worker := range cfg.Workers {
		run, known := handlers[worker.Name]
		if !known {
			return nil, invalidWorker(ctx, worker.Name, errUnknownWorker)
		}

		if _, seen := enabled[worker.Name]; seen {
			return nil, invalidWorker(ctx, worker.Name, errDuplicateWorker)
		}

		enabled[worker.Name] = worker.Enabled
		if worker.Enabled && (len(requested) == 0 || slices.Contains(requested, worker.Name)) {
			workers = append(workers, workerEntry{name: worker.Name, run: run})
		}
	}

	for _, name := range requested {
		if !enabled[name] {
			return nil, invalidWorker(ctx, name, errUnavailableWorker)
		}
	}

	return workers, nil
}

func launchWorkers(
	dispatchCtx context.Context,
	dotfiles string,
	workers []workerEntry,
	workerDone chan<- workerOutcome,
) {
	for _, current := range workers {
		go func(name string, fn func(context.Context, string) error) {
			defer func() {
				if recovered := recover(); recovered != nil {
					workerDone <- workerOutcome{name: name, err: fmt.Errorf("panic: %v", recovered)}
				}
			}()
			workerDone <- workerOutcome{name: name, err: fn(dispatchCtx, dotfiles)}
		}(
			current.name,
			current.run,
		)
	}
}

var errInterrupted = errors.New("interrupted")

func drainActiveWorkers(
	ctx context.Context,
	sigCh <-chan os.Signal,
	workerDone <-chan workerOutcome,
	active int,
	cancel context.CancelFunc,
	dispatchLogger *telemetry.Logger,
) error {
	var failures []error

	for active > 0 {
		select {
		case <-sigCh:
			cancel()
			sigCh = nil
			failures = append(failures, errInterrupted)
		case result := <-workerDone:
			if result.err != nil {
				dispatchLogger.WarnContextWithErr(ctx, "WARN: "+result.name, result.err)
				failures = append(failures, fmt.Errorf("%s: %w", result.name, result.err))
			}

			active--
		}
	}

	if ctx.Err() != nil {
		slog.WarnContext(ctx, "dispatch: context cancelled after drain")
		failures = append(failures, fmt.Errorf("context cancelled: %w", ctx.Err()))
	}

	return errors.Join(failures...)
}

// RunWorkers checks the request and runs enabled workers concurrently.
//
// An empty request selects all enabled workers. A busy dispatch skips work.
//
// Example:
//
//	if err := dispatch.RunWorkers(ctx, []string{"updater"}); err != nil {
//		return err
//	}
func RunWorkers(ctx context.Context, selectedWorkers []string) error {
	cfg, err := catalog.DefaultDispatchConfig()
	if err != nil {
		slog.ErrorContext(ctx, "loading dispatch configuration", "err", err)

		return fmt.Errorf("loading dispatch configuration: %w", err)
	}

	return runWorkers(ctx, selectedWorkers, cfg)
}

func runWorkers(
	ctx context.Context,
	selectedWorkers []string,
	dispatchConfig *catalog.DispatchConfig,
) error {
	dotfiles := os.Getenv("DOTDOTFILES")
	if dotfiles == "" {
		dotfiles = filepath.Join(os.Getenv(homeEnvKey), ".dotfiles")
	}

	cacheDir := util.ResolveConfigPath("${XDG_CACHE_HOME}/dotfiles", dotfiles)
	logPath := util.ResolveConfigPath(dispatchConfig.LogPath, dotfiles)
	if logPath == "" {
		logPath = filepath.Join(cacheDir, "dispatch.log")
	}

	// A sync the updater starts runs inside this process and holds this log
	// open, so it must know which log it cannot rotate.
	_ = os.Setenv("DOTFILES_DISPATCH_LOG", logPath)
	dispatchLogger, err := telemetry.NewLogger(logPath)
	if err != nil {
		slog.ErrorContext(ctx, "dispatch: creating logger", "err", err)

		return fmt.Errorf("creating dispatch logger: %w", err)
	}
	defer dispatchLogger.Close()
	ctx = runner.WithLogger(ctx, dispatchLogger)

	statusDir := util.ResolveConfigPath(dispatchConfig.StatusDir, dotfiles)
	if statusDir == "" {
		statusDir = filepath.Join(cacheDir, "dispatch.lock")
	}

	workers, err := buildWorkersFromConfig(
		ctx,
		statusDir,
		dispatchConfig,
		dispatchLogger,
		selectedWorkers,
	)
	if err != nil {
		return err
	}

	if len(workers) == 0 {
		return nil
	}

	if err := util.MkdirAll(filepath.Dir(filepath.Clean(logPath)), 0o755); err != nil {
		return fmt.Errorf("creating log directory: %w", err)
	}

	if err := util.MkdirAll(filepath.Clean(filepath.Join(dotfiles, ".cache")), 0o755); err != nil {
		return fmt.Errorf("creating cache directory: %w", err)
	}

	lockPath := util.ResolveConfigPath(dispatchConfig.LockFile, dotfiles)
	if lockPath == "" {
		lockPath = filepath.Join(cacheDir, "dispatch.flock")
	}

	lockFile, flockFdInt, acquired, err := acquireDispatchLock(ctx, lockPath, dispatchLogger)
	if err != nil {
		return err
	}

	if !acquired {
		return nil
	}

	defer lockFile.Close()
	defer func() {
		_ = syscall.Flock(flockFdInt, syscall.LOCK_UN)
	}()

	if err := writeDispatchPID(ctx, statusDir); err != nil {
		return err
	}

	workerDone := make(chan workerOutcome, len(workers))
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	defer signal.Stop(sigCh)

	dispatchCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	logWorkersStart(ctx, workers, dispatchLogger)
	launchWorkers(dispatchCtx, dotfiles, workers, workerDone)

	err = drainActiveWorkers(ctx, sigCh, workerDone, len(workers), cancel, dispatchLogger)

	return errors.Join(err, removeDispatchStatus(statusDir))
}

func logWorkersStart(ctx context.Context, workers []workerEntry, logger *telemetry.Logger) {
	workerNames := make([]string, 0, len(workers))
	for _, current := range workers {
		workerNames = append(workerNames, current.name)
	}

	logger.InfoContext(ctx, "starting workers: "+strings.Join(workerNames, ", "))
}

const dispatchLockFileMode = 0o666

var errLockFDOutOfBounds = errors.New("lock file descriptor exceeds int bounds")

func acquireDispatchLock(
	ctx context.Context,
	lockPath string,
	dispatchLogger *telemetry.Logger,
) (*os.File, int, bool, error) {
	cleanLockPath := filepath.Clean(lockPath)
	lockDir := filepath.Dir(cleanLockPath)
	if err := util.MkdirAll(lockDir, 0o755); err != nil {
		return nil, 0, false, fmt.Errorf("creating lock directory: %w", err)
	}

	lockRoot, err := os.OpenRoot(lockDir)
	if err != nil {
		return nil, 0, false, fmt.Errorf("opening dispatch lock directory: %w", err)
	}
	defer lockRoot.Close()

	lockFile, err := lockRoot.OpenFile(
		filepath.Base(cleanLockPath),
		os.O_CREATE|os.O_RDWR,
		dispatchLockFileMode,
	)
	if err != nil {
		return nil, 0, false, fmt.Errorf("opening dispatch lock file: %w", err)
	}

	flockFd := lockFile.Fd()
	if uint64(flockFd) > uint64(^uint(0)>>1) {
		_ = lockFile.Close()

		return nil, 0, false, fmt.Errorf("%w: %d", errLockFDOutOfBounds, flockFd)
	}

	flockFdInt := int(flockFd)
	acquired, err := tryDispatchLock(flockFdInt)
	if err != nil {
		_ = lockFile.Close()

		return nil, 0, false, err
	}

	if !acquired {
		_ = lockFile.Close()
		dispatchLogger.WarnContext(ctx, "another dispatch already running, exiting")

		return nil, 0, false, nil
	}

	return lockFile, flockFdInt, true, nil
}

func tryDispatchLock(fd int) (bool, error) {
	err := syscall.Flock(fd, syscall.LOCK_EX|syscall.LOCK_NB)
	if errors.Is(err, syscall.EWOULDBLOCK) {
		return false, nil
	}

	if err != nil {
		slog.Warn("acquiring dispatch lock", "err", err)

		return false, fmt.Errorf("acquiring dispatch lock: %w", err)
	}

	return true, nil
}

func removeDispatchStatus(dir string) error {
	dir = filepath.Clean(dir)
	parent, err := os.OpenRoot(filepath.Dir(dir))
	if err != nil {
		slog.Warn("opening dispatch cache", "err", err)

		return fmt.Errorf("opening dispatch cache: %w", err)
	}

	defer parent.Close()
	base := filepath.Base(dir)

	for _, name := range []string{"status", "pid"} {
		err = parent.Remove(filepath.Join(base, name))
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			slog.Warn("removing dispatch status", "err", err)

			return fmt.Errorf("removing dispatch status: %w", err)
		}
	}

	// Keep unrelated files in a shared status directory.
	err = parent.Remove(base)
	if err != nil && !errors.Is(err, syscall.ENOTEMPTY) && !errors.Is(err, os.ErrNotExist) {
		slog.Warn("removing dispatch status directory", "err", err)

		return fmt.Errorf("removing dispatch status directory: %w", err)
	}

	return nil
}

func writeDispatchPID(ctx context.Context, statusDir string) error {
	cleanStatusDir := filepath.Clean(statusDir)
	if err := util.MkdirAll(cleanStatusDir, 0o755); err != nil {
		slog.WarnContext(ctx, "dispatch: creating status directory", "err", err)

		return fmt.Errorf("creating status directory: %w", err)
	}

	statusRoot, err := os.OpenRoot(cleanStatusDir)
	if err != nil {
		slog.WarnContext(ctx, "dispatch: opening status directory", "err", err)

		return fmt.Errorf("opening status directory: %w", err)
	}
	defer statusRoot.Close()

	if err := statusRoot.Remove("status"); err != nil && !errors.Is(err, os.ErrNotExist) {
		slog.WarnContext(ctx, "clearing stale dispatch status", "err", err)

		return fmt.Errorf("clearing stale dispatch status: %w", err)
	}

	if err := statusRoot.WriteFile("pid", fmt.Appendf(nil, "%d", os.Getpid()), 0o600); err != nil {
		slog.WarnContext(ctx, "dispatch: writing pid file", "err", err)

		return fmt.Errorf("writing pid file: %w", err)
	}

	return nil
}
