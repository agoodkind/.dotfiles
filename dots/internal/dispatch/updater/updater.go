// Package updater schedules syncs for new commits and weekly maintenance.
package updater

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"goodkind.io/.dotfiles/internal/clock"
	syncer "goodkind.io/.dotfiles/internal/sync"
	"goodkind.io/.dotfiles/internal/sync/repository"
	"goodkind.io/.dotfiles/internal/telemetry"
	"goodkind.io/.dotfiles/internal/util"
)

// Run selects at most one sync for each dispatch.
//
// Repository updates and the weekly schedule share the manual sync lock.
//
// Example:
//
//	if err := updater.Run(ctx, root, statusDir, marker, hours, logger); err != nil {
//		return err
//	}
func Run(
	ctx context.Context,
	dotfiles string,
	statusDir string,
	weeklyMarkerPath string,
	weeklyHours int64,
	dispatchLogger *telemetry.Logger,
) error {
	var statusFile string
	defer func() {
		if statusFile != "" {
			if err := os.Remove(statusFile); err != nil && !errors.Is(err, os.ErrNotExist) {
				slog.WarnContext(ctx, "clearing updater status", "err", err)
			}
		}
	}()

	err := syncer.RunScheduled(
		ctx,
		func(ctx context.Context) (syncer.Mode, string, error) {
			_, _, revision, err := repository.UpdateRepo(ctx, dotfiles, dispatchLogger)
			if errors.Is(err, repository.ErrReleasePending) {
				dispatchLogger.InfoContext(ctx, "Waiting for a dots release for this checkout")
				return syncer.Quick, "", nil
			}

			if err != nil {
				slog.WarnContext(ctx, "updating dotfiles", "err", err)

				return syncer.Quick, "", fmt.Errorf("updating dotfiles: %w", err)
			}

			due, err := needsWeeklyUpdate(weeklyMarkerPath, weeklyHours)
			if err != nil {
				return syncer.Quick, "", err
			}

			pending, err := syncer.NeedsSync(revision)
			if err != nil {
				return syncer.Quick, "", fmt.Errorf("checking sync status: %w", err)
			}

			mode, needed := selectMode(pending, due, util.ZinitDir())
			if !needed {
				dispatchLogger.InfoContext(
					ctx,
					"Sync already applied the local revision and weekly maintenance is not due",
				)

				return mode, "", nil
			}

			status := "sync"
			if mode == syncer.Extensive {
				status = "weekly"
			}

			if statusDir != "" {
				statusFile = filepath.Join(statusDir, "status")
				if err := os.WriteFile(statusFile, []byte(status), 0o600); err != nil {
					slog.WarnContext(ctx, "writing sync status", "err", err)

					return mode, "", fmt.Errorf("writing sync status: %w", err)
				}
			}

			dispatchLogger.InfoContext(ctx, "Starting background "+status)

			return mode, revision, nil
		},
	)

	if errors.Is(err, syncer.ErrSyncAlreadyRunning) {
		dispatchLogger.InfoContext(ctx, "Another sync is running. The updater skipped this sync.")
		return nil
	}

	if err != nil {
		slog.ErrorContext(ctx, "background sync failed", "err", err)

		return fmt.Errorf("background sync: %w", err)
	}

	return nil
}

func selectMode(pending, due bool, zinitDir string) (syncer.Mode, bool) {
	if due {
		return syncer.Extensive, true
	}

	_, err := os.Stat(filepath.Join(zinitDir, "zinit.zsh"))

	return syncer.Quick, pending || err != nil
}

func needsWeeklyUpdate(marker string, hours int64) (bool, error) {
	raw, err := os.ReadFile(filepath.Clean(marker))
	if errors.Is(err, os.ErrNotExist) {
		return true, nil
	}

	if err != nil {
		slog.Error("reading weekly marker", "err", err)
		return false, fmt.Errorf("reading weekly marker: %w", err)
	}

	last, err := strconv.ParseInt(strings.TrimSpace(string(raw)), 10, 64)
	if err != nil {
		slog.Warn("invalid weekly marker, scheduling extensive sync", "err", err)
		return true, nil
	}

	if hours == 0 {
		hours = 168
	}

	now := clock.Now().Unix()
	if last > now || last < 0 {
		slog.Warn("weekly timestamp outside the valid range", "timestamp", last)
		return true, nil
	}

	return (now-last)/3600 >= hours, nil
}
