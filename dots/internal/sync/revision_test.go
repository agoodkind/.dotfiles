package sync

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestRestartSync(t *testing.T) {
	if revision := os.Getenv(resumeEnv); revision != "" {
		want := []string{
			"--skip-git",
			"--extensive",
			"--use-defaults",
			"--strict",
			"--skip-cursor-sync",
		}
		if !slices.Equal(os.Args[4:], want) {
			t.Fatalf("updated sync arguments = %v, want %v", os.Args[4:], want)
		}

		lock, err := acquireSyncLock(t.Context(), nil, true)
		if err != nil {
			t.Fatal(err)
		}
		defer lock.Close()

		if err := writeMarker(revisionMarker(), revision); err != nil {
			t.Fatal(err)
		}

		return
	}

	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CACHE_HOME", home)
	t.Setenv("DOTDOTFILES", home)
	t.Setenv("DOTFILES_LOG", filepath.Join(home, "sync.log"))

	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}

	t.Setenv("TEST_SYNC_BINARY", binary)
	options := Options{Mode: Extensive, UseDefaults: true, StrictMode: true, SkipCursorSync: true}
	logger, _, err := openSyncLogger()
	if err != nil {
		t.Fatal(err)
	}
	defer logger.Close()

	lock, err := acquireSyncLock(t.Context(), logger, false)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()

	const revision = "new"
	if err := apply(t.Context(), options, home, logger, lock, revision, false); err == nil {
		t.Fatal("sync succeeded without a bootstrap script")
	}

	if pending, err := NeedsSync(revision); err != nil || !pending {
		t.Fatalf("failed bootstrap must leave the revision pending: %v", err)
	}

	if err := apply(t.Context(), options, "testdata", logger, lock, revision, false); err != nil {
		t.Fatal(err)
	}

	if pending, err := NeedsSync(revision); err != nil || pending {
		t.Fatalf("updated checkout did not apply: %v", err)
	}

	if _, err := acquireSyncLock(t.Context(), logger, false); !errors.Is(
		err,
		ErrSyncAlreadyRunning,
	) {
		t.Fatalf("child released the parent's sync lock: %v", err)
	}
}
