package updater

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	syncer "goodkind.io/.dotfiles/internal/sync"
	"goodkind.io/.dotfiles/internal/telemetry"
)

func TestBusySyncLeavesWeeklyMaintenanceDue(t *testing.T) {
	dir := t.TempDir()
	marker := filepath.Join(dir, "weekly_update")
	if err := os.WriteFile(marker, []byte("1"), 0o600); err != nil {
		t.Fatal(err)
	}

	logger, err := telemetry.NewLogger(filepath.Join(dir, "dispatch.log"))
	if err != nil {
		t.Fatal(err)
	}

	defer logger.Close()

	var events []string
	syncErr := fmt.Errorf("sync: %w", syncer.ErrSyncAlreadyRunning)
	job := backgroundSync{
		logger:           logger,
		weeklyMarkerPath: marker,
		run:              func(context.Context, syncer.Options) error { return syncErr },
		upgrade: func(context.Context, *telemetry.Logger) {
			events = append(events, "upgrade")
		},
		notify: func(level, _ string) { events = append(events, level) },
	}
	synctest.Test(
		t,
		func(t *testing.T) {
			for _, mode := range []syncMode{quickSync, weeklySync} {
				if err := job.execute(t.Context(), "", mode); err != nil {
					t.Fatal(err)
				}

				if len(events) != 0 || readEpoch(marker) != 1 || !needsWeeklyUpdate(marker, 168) {
					t.Fatalf(
						"busy sync ran %v and left weekly marker %d",
						events,
						readEpoch(marker),
					)
				}
			}

			syncErr = nil
			if err := job.execute(t.Context(), "", weeklySync); err != nil {
				t.Fatal(err)
			}

			if !slices.Equal(events, []string{"upgrade", "success"}) {
				t.Fatalf("weekly retry ran %v, want upgrade followed by success", events)
			}

			if readEpoch(marker) != time.Now().Unix() || needsWeeklyUpdate(marker, 168) {
				t.Fatalf("weekly retry did not record completion: %d", readEpoch(marker))
			}
		},
	)
}
