package cli

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"

	"github.com/spf13/cobra"

	"goodkind.io/.dotfiles/internal/clock"
	"goodkind.io/.dotfiles/internal/storage"
	"goodkind.io/.dotfiles/internal/telemetry"
)

func newStorageCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "storage",
		Short: "Manage temporary cleanup, build cache caps, and build-root links",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return cmd.Help()
		},
	}

	cmd.AddCommand(
		newStorageCleanCmd(),
		newStorageEvictCmd(),
		newStorageSyncLinksCmd(),
		newStorageInstallServicesCmd(),
	)

	return cmd
}

func newStorageCleanCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "clean",
		Short: "Prune old temporary files and enforce build cache size caps",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runStorageClean(cmd)
		},
	}
}

func newStorageEvictCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "evict",
		Short: "Evict the oldest entries from size-only build caches",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runStorageEvict(cmd)
		},
	}
}

func newStorageSyncLinksCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "sync-links",
		Short: "Point the build-root symlink at the highest-priority mounted volume",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runStorageSyncLinks(cmd)
		},
	}
}

func newStorageInstallServicesCmd() *cobra.Command {
	var dryRun bool

	cmd := &cobra.Command{
		Use:   "install-services",
		Short: "Install and activate launchd or systemd user units for dots storage",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runStorageInstallServices(cmd, dryRun)
		},
	}
	cmd.Flags().BoolVar(
		&dryRun,
		"dry-run",
		false,
		"Render service units without writing or activating them",
	)

	return cmd
}

func openStorageLogger() (*telemetry.Logger, string, error) {
	cacheHome := os.Getenv("XDG_CACHE_HOME")
	if cacheHome == "" {
		cacheHome = filepath.Join(os.Getenv(homeEnvKey), ".cache")
	}

	logPath := filepath.Join(cacheHome, "dotfiles", "storage.log")
	logger, err := telemetry.NewLogger(logPath)
	if err != nil {
		slog.Error("cli: openStorageLogger: opening storage logger", "path", logPath, "err", err)

		return nil, logPath, fmt.Errorf("open storage logger: %w", err)
	}

	return logger, logPath, nil
}

// runStorageJob loads the storage config, runs job, and logs its summary. It
// queues a shell notification when either step fails.
func runStorageJob(
	cmd *cobra.Command,
	name string,
	job func(ctx context.Context, cfg storage.Config) (string, error),
) error {
	ctx := telemetry.WithRun(cmd.Context())
	logger, logPath, err := openStorageLogger()
	if err != nil {
		return err
	}

	defer func() { _ = logger.Close() }()

	var summary string

	cfg, err := storage.Load("")
	if err == nil {
		summary, err = job(ctx, cfg)
	}

	if err != nil {
		slog.ErrorContext(ctx, "cli: runStorageJob: running job", "job", name, "err", err)
		logger.ErrorContextWithErr(ctx, "running storage "+name, err)
		_ = telemetry.Notify(
			"error",
			"dots storage "+name+" failed: "+err.Error(),
			logPath,
			telemetry.RunID(ctx),
		)

		return fmt.Errorf("run storage %s: %w", name, err)
	}

	logger.InfoContext(ctx, summary)

	return nil
}

func runStorageClean(cmd *cobra.Command) error {
	return runStorageJob(
		cmd,
		"clean",
		func(ctx context.Context, cfg storage.Config) (string, error) {
			report, err := storage.Clean(ctx, cfg, clock.Now())

			return fmt.Sprintf(
				"storage clean removed %d temp files, %d temp dirs, and %d cache entries (%d bytes)",
				report.TempFilesRemoved,
				report.TempDirsRemoved,
				report.CacheEntriesTrimed,
				report.CacheBytesFreed,
			), err
		},
	)
}

func runStorageEvict(cmd *cobra.Command) error {
	return runStorageJob(
		cmd,
		"evict",
		func(ctx context.Context, cfg storage.Config) (string, error) {
			report, err := storage.Evict(ctx, cfg)

			return fmt.Sprintf(
				"storage evict removed %d cache entries (%d bytes)",
				report.CacheEntriesTrimed,
				report.CacheBytesFreed,
			), err
		},
	)
}

func runStorageSyncLinks(cmd *cobra.Command) error {
	return runStorageJob(
		cmd,
		"sync-links",
		func(ctx context.Context, cfg storage.Config) (string, error) {
			target, err := storage.SyncLinks(ctx, cfg)
			if err != nil {
				slog.ErrorContext(ctx, "cli: runStorageSyncLinks: syncing links", "err", err)

				return "", fmt.Errorf("sync build-root symlink: %w", err)
			}

			return "build-root symlink points to " + target, nil
		},
	)
}

func runStorageInstallServices(cmd *cobra.Command, dryRun bool) error {
	ctx := telemetry.WithRun(cmd.Context())
	dotsBinary, err := os.Executable()
	if err != nil {
		slog.ErrorContext(ctx, "cli: runStorageInstallServices: resolving executable", "err", err)

		return fmt.Errorf("resolve dots executable path: %w", err)
	}

	cfg, err := storage.Load("")
	if err != nil {
		slog.ErrorContext(ctx, "cli: runStorageInstallServices: loading config", "err", err)

		return fmt.Errorf("load storage config: %w", err)
	}

	if err := storage.InstallServices(ctx, dotsBinary, cfg, dryRun); err != nil {
		slog.ErrorContext(ctx, "cli: runStorageInstallServices: installing units", "err", err)

		return fmt.Errorf("install storage services: %w", err)
	}

	return nil
}
