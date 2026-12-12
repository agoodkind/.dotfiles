package dispatch

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"

	"goodkind.io/.dotfiles/internal/telemetry"
)

// RunAndNotify runs the selected workers and reports failures at login.
//
// Zsh checks stderr for confirmation before it queues a bootstrap error.
//
// Example:
//
//	if err := dispatch.RunAndNotify(ctx, workers, stderr); err != nil {
//		return err
//	}
func RunAndNotify(ctx context.Context, workers []string, stderr io.Writer) error {
	ctx = telemetry.WithRun(ctx)
	logPath := os.Getenv("DOTFILES_LOG")
	if logPath == "" {
		logPath = filepath.Join(os.Getenv(homeEnvKey), ".cache", "dotfiles", "dots.log")
	}

	logger, err := telemetry.NewLogger(logPath)
	if err != nil {
		slog.ErrorContext(ctx, "opening dispatch command log", "err", err)

		return fmt.Errorf("opening dispatch log: %w", err)
	}
	defer logger.Close()

	if err := RunWorkers(ctx, workers); err != nil {
		logger.ErrorContextWithErr(ctx, "dispatch failed", err)
		message := "Background dispatch failed: " + strings.Join(strings.Fields(err.Error()), " ")
		if notifyErr := telemetry.Notify(
			"error",
			message,
			logPath,
			telemetry.RunID(ctx),
		); notifyErr != nil {
			logger.ErrorContextWithErr(ctx, "could not queue dispatch notification", notifyErr)
		} else if os.Getenv("DOTFILES_BACKGROUND_DISPATCH") == "1" {
			// Zsh reports bootstrap failures only if dispatch did not queue a notice.
			fmt.Fprintln(stderr, "dots: dispatch notification queued")
		}

		return fmt.Errorf("dispatch: %w", err)
	}

	return nil
}
