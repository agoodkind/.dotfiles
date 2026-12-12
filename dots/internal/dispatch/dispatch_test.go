package dispatch

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"goodkind.io/.dotfiles/internal/catalog"
	"goodkind.io/.dotfiles/internal/telemetry"
)

func TestDispatchReportsLockErrors(t *testing.T) {
	acquired, err := tryDispatchLock(-1)
	if acquired || !errors.Is(err, syscall.EBADF) {
		t.Fatalf("invalid lock descriptor returned acquired=%v, err=%v", acquired, err)
	}
}

func TestDispatchClearsStaleStatusAndPreservesOtherFiles(t *testing.T) {
	dir := t.TempDir()

	for _, name := range []string{"status", "other"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("weekly"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	if err := writeDispatchPID(t.Context(), dir); err != nil {
		t.Fatal(err)
	}

	if _, err := os.Stat(filepath.Join(dir, "status")); !os.IsNotExist(err) {
		t.Fatalf("stale weekly status remains: %v", err)
	}

	if err := removeDispatchStatus(dir); err != nil {
		t.Fatal(err)
	}

	if _, err := os.Stat(filepath.Join(dir, "other")); err != nil {
		t.Fatalf("dispatch removed an unrelated file: %v", err)
	}
}

func TestRunWorkersRejectsMissingCatalog(t *testing.T) {
	t.Setenv("DOTFILES_CONFIG_DIR", t.TempDir())
	if err := RunWorkers(t.Context(), []string{"zwc-recompile"}); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected a missing catalog error, got %v", err)
	}
}

func TestDispatchSkipsDisabledWorkersAndRejectsInvalidSelections(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("DOTDOTFILES", home)
	t.Setenv("DOTFILES_DISPATCH_LOG", "")
	lock := filepath.Join(home, "dispatch.flock")
	cfg := &catalog.DispatchConfig{
		Workers:  []catalog.DispatchWorker{{Name: "updater", Enabled: false}},
		LockFile: lock,
	}

	if err := runWorkers(t.Context(), nil, cfg); err != nil {
		t.Fatalf("dispatch with all workers disabled: %v", err)
	}

	cfg.Workers = append(cfg.Workers, catalog.DispatchWorker{Name: "zwc-recompile", Enabled: true})

	for _, request := range [][]string{
		{"updater"},
		{"updatre"},
		{"zwc-recompile", "updatre"},
		{""},
	} {
		err := runWorkers(t.Context(), request, cfg)
		if !errors.Is(err, errUnavailableWorker) {
			t.Fatalf("dispatch %q returned %v", request, err)
		}
	}

	if _, err := os.Stat(lock); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("dispatch attempted to start workers, lock check returned %v", err)
	}
}

func TestDispatchValidatesConfiguredWorkers(t *testing.T) {
	worker := catalog.DispatchWorker{Name: "updater", Enabled: true}
	cfg := &catalog.DispatchConfig{Workers: []catalog.DispatchWorker{worker, worker}}
	if _, err := buildWorkersFromConfig(t.Context(), "", cfg, nil, nil); !errors.Is(
		err,
		errDuplicateWorker,
	) {
		t.Fatalf("duplicate worker returned %v", err)
	}

	cfg.Workers[1].Name = "updatre"
	if _, err := buildWorkersFromConfig(t.Context(), "", cfg, nil, nil); !errors.Is(
		err,
		errUnknownWorker,
	) {
		t.Fatalf("unknown worker returned %v", err)
	}

	cfg.Workers[1].Name = "zwc-recompile"
	requested := []string{"zwc-recompile", "zwc-recompile"}
	workers, err := buildWorkersFromConfig(t.Context(), "", cfg, nil, requested)
	if err != nil || len(workers) != 1 || workers[0].name != "zwc-recompile" {
		t.Fatalf("expected only zwc-recompile, got %v and error %v", workers, err)
	}
}

func TestDrainActiveWorkersReturnsEveryFailure(t *testing.T) {
	logger, err := telemetry.NewLogger(filepath.Join(t.TempDir(), "dispatch.log"))
	if err != nil {
		t.Fatal(err)
	}
	defer logger.Close()

	done := make(chan workerOutcome, 3)
	done <- workerOutcome{name: "updater", err: os.ErrPermission}
	done <- workerOutcome{name: "path-cache-rebuild"}
	done <- workerOutcome{name: "zwc-recompile", err: os.ErrNotExist}

	err = drainActiveWorkers(t.Context(), nil, done, len(done), nil, logger)
	if !errors.Is(err, os.ErrPermission) || !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected both worker failures, got %v", err)
	}

	for _, name := range []string{"updater", "zwc-recompile"} {
		if !strings.Contains(err.Error(), name) {
			t.Errorf("dispatch error omitted %s: %v", name, err)
		}
	}
}

func TestDrainActiveWorkersInterruptCancelsWorker(t *testing.T) {
	signals := make(chan os.Signal, 1)
	signals <- os.Interrupt
	done := make(chan workerOutcome, 1)
	cancel := func() {
		done <- workerOutcome{name: "updater"}
	}

	err := drainActiveWorkers(t.Context(), signals, done, 1, cancel, nil)
	if !errors.Is(err, errInterrupted) || len(done) != 0 {
		t.Fatalf("expected dispatch to report the interrupt, got %v", err)
	}
}
