package runner_test

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"goodkind.io/.dotfiles/internal/runner"
	"goodkind.io/.dotfiles/internal/telemetry"
)

func TestConcurrentCommandLogs(t *testing.T) {
	dir := t.TempDir()
	newContext := func(parent context.Context, name string) context.Context {
		t.Helper()
		logger, err := telemetry.NewLogger(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}

		t.Cleanup(func() {
			if err := logger.Close(); err != nil {
				t.Error(err)
			}
		})

		return runner.WithLogger(parent, logger)
	}
	dispatch := newContext(t.Context(), "dispatch")
	update := newContext(dispatch, "update")

	var workers sync.WaitGroup

	for name, ctx := range map[string]context.Context{"dispatch": dispatch, "update": update} {
		workers.Go(func() {
			cmd := runner.CommandWithContext(ctx, "", "echo")
			if _, err := io.WriteString(cmd.Stdout, name+"-stdout"); err != nil {
				t.Error(err)
			}

			if _, err := io.WriteString(cmd.Stderr, name+"-stderr"); err != nil {
				t.Error(err)
			}
		})
	}

	workers.Wait()

	for name, other := range map[string]string{"dispatch": "update", "update": "dispatch"} {
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}

		for _, stream := range []string{"-stdout", "-stderr"} {
			if !strings.Contains(string(data), name+stream) ||
				strings.Contains(string(data), other+stream) {
				t.Errorf("unexpected %s log: %s", name, data)
			}
		}
	}
}
