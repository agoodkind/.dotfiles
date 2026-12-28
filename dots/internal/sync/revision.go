package sync

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"syscall"

	"github.com/go-git/go-git/v5"

	"goodkind.io/.dotfiles/internal/runner"
	"goodkind.io/.dotfiles/internal/sync/repository"
	"goodkind.io/.dotfiles/internal/telemetry"
)

const (
	syncLockMode    = 0o666
	resumeEnv       = "DOTS_SYNC_REVISION"
	inheritedLockFD = 3
)

var (
	errLockDescriptor  = errors.New("lock file descriptor exceeds int bounds")
	errWrongLock       = errors.New("sync did not inherit the active lock")
	errRevisionChanged = errors.New("the dotfiles checkout changed during sync")
	errNotApplied      = errors.New("updated sync did not record the checkout revision")
)

// The parent passes its locked file as the first ExtraFiles entry.
// Both processes close their own descriptor. The last close releases the lock.
func openLock(path string, inherited bool) (*os.File, error) {
	if !inherited {
		file, err := os.OpenFile(filepath.Clean(path), os.O_CREATE|os.O_RDWR, syncLockMode)
		if err != nil {
			slog.Error("opening sync lock", "err", err)

			return nil, fmt.Errorf("opening sync lock: %w", err)
		}

		return file, nil
	}

	file := os.NewFile(inheritedLockFD, path)
	syscall.CloseOnExec(inheritedLockFD)
	actual, err := file.Stat()
	if err != nil {
		_ = file.Close()

		return nil, fmt.Errorf("reading inherited sync lock: %w", err)
	}

	expected, err := os.Stat(path)
	if err != nil || !os.SameFile(actual, expected) {
		_ = file.Close()

		return nil, errors.Join(errWrongLock, err)
	}

	return file, nil
}

func apply(
	ctx context.Context,
	options Options,
	dotfiles string,
	logger *telemetry.Logger,
	lock *os.File,
	revision string,
	resumed bool,
) error {
	if revision == "" && !options.DryRun {
		done := logger.SectionContext(ctx, "Updating git repo")
		head, err := repository.UpdateGitRepoSync(
			ctx,
			options.SkipGit || options.SkipNetwork,
			logger,
		)
		done()
		if err != nil {
			slog.ErrorContext(ctx, "updating dotfiles", "err", err)

			return fmt.Errorf("updating dotfiles: %w", err)
		}

		revision = head
	}

	if resumed {
		if err := verifyRevision(ctx, dotfiles, revision); err != nil {
			return err
		}
	}

	if revision != "" && !resumed && !options.SkipCorpusSync {
		pending, err := NeedsSync(revision)
		if err != nil {
			return err
		}

		if pending {
			logger.InfoContext(ctx, "Starting sync from the updated checkout")

			return restartSync(ctx, options, dotfiles, lock, revision)
		}
	}

	return execute(ctx, options, dotfiles, logger, runSteps, revision)
}

func restartSync(
	ctx context.Context,
	options Options,
	dotfiles string,
	lock *os.File,
	revision string,
) error {
	args := []string{filepath.Join(dotfiles, "sync.sh"), "--skip-git"}
	switch options.Mode {
	case Quick:
		args = append(args, "--quick")
	case Extensive:
		args = append(args, "--extensive")
	case Standard:
	}

	if options.UseDefaults {
		args = append(args, "--use-defaults")
	}

	if options.StrictMode {
		args = append(args, "--strict")
	}

	if options.SkipCursorSync {
		args = append(args, "--skip-cursor-sync")
	}

	cmd := runner.CommandWithContext(ctx, "", "bash", args...)
	cmd.ExtraFiles = []*os.File{lock}
	cmd.Env = append(os.Environ(), resumeEnv+"="+revision)
	cmd.Stdout = os.Stdout
	if err := cmd.Run(); err != nil {
		slog.ErrorContext(ctx, "running updated sync", "err", err)

		return fmt.Errorf("applying %s (see %s): %w", revision, os.Getenv(dotfilesLogEnvKey), err)
	}

	pending, err := NeedsSync(revision)
	if err != nil {
		return err
	}

	if pending {
		return fmt.Errorf("%w: %s", errNotApplied, revision)
	}

	return nil
}

func verifyRevision(ctx context.Context, dotfiles, revision string) error {
	repo, err := git.PlainOpen(dotfiles)
	if err != nil {
		slog.ErrorContext(ctx, "opening dotfiles checkout", "err", err)

		return fmt.Errorf("open dotfiles checkout: %w", err)
	}

	head, err := repo.Head()
	if err != nil {
		slog.ErrorContext(ctx, "checking dotfiles revision", "err", err)

		return fmt.Errorf("checking dotfiles revision: %w", err)
	}

	if head.Hash().String() != revision {
		return errRevisionChanged
	}

	return nil
}
