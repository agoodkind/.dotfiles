package dispatch

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"goodkind.io/.dotfiles/internal/telemetry"
)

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
