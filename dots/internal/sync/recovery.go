package sync

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"goodkind.io/.dotfiles/internal/catalog"
	"goodkind.io/.dotfiles/internal/gitdir"
	"goodkind.io/.dotfiles/internal/sync/repository"
)

var (
	errRecoveryDisabled  = errors.New("enable the updater to recover the checkout")
	errRecoveryWorktree  = errors.New("run recovery from the main checkout")
	errRecoveryUnchanged = errors.New(
		"origin/main did not advance the checkout. Fix the build and retry",
	)
)

// RecoverCheckout tries one fast-forward after a failed build.
//
// The cached binary updates only the checkout. Bootstrap must rebuild
// dots before it can dispatch workers or record a successful sync.
//
// Example:
//
//	if err := sync.RecoverCheckout(ctx); err != nil {
//		return err
//	}
func RecoverCheckout(ctx context.Context) error {
	dotfiles := resolveDotfilesEnv()
	logger, _, err := openSyncLogger()
	if err != nil {
		return err
	}
	defer logger.Close()

	lock, err := acquireSyncLock(ctx, logger, false)
	if err != nil {
		return err
	}
	defer lock.Close()

	layout, err := gitdir.Resolve(ctx, dotfiles, logger)
	if err != nil {
		slog.ErrorContext(ctx, "checking the recovery checkout", "err", err)

		return fmt.Errorf("checking the recovery checkout: %w", err)
	}

	if layout.IsWorktree {
		return errRecoveryWorktree
	}

	cfg, err := catalog.DefaultDispatchConfig()
	if err != nil {
		slog.ErrorContext(ctx, "loading dispatch configuration", "err", err)

		return fmt.Errorf("loading dispatch configuration: %w", err)
	}

	for _, worker := range cfg.Workers {
		if worker.Name != "updater" || !worker.Enabled {
			continue
		}

		pulled, _, _, updateErr := repository.UpdateRepo(ctx, dotfiles, logger)
		if updateErr != nil {
			slog.ErrorContext(ctx, "recovering checkout", "err", updateErr)

			return fmt.Errorf("recovering checkout: %w", updateErr)
		}

		if !pulled {
			return errRecoveryUnchanged
		}

		return nil
	}

	return errRecoveryDisabled
}
