package cli

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func TestManualSyncReportsTemporaryFailureWhenBusy(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("DOTDOTFILES", filepath.Join(home, ".dotfiles"))
	t.Setenv("DOTFILES_LOG", filepath.Join(home, "sync.log"))
	if err := os.Mkdir(filepath.Join(home, ".cache"), 0o700); err != nil {
		t.Fatal(err)
	}

	lock, err := os.Create(filepath.Join(home, ".cache", "dotfiles_sync.flock"))
	if err != nil {
		t.Fatal(err)
	}

	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		t.Fatal(err)
	}

	if status := Run([]string{"sync", "--quick", "--skip-git", "--dry-run"}); status != 75 {
		t.Fatalf("a busy sync returned %d, want temporary failure (75)", status)
	}
}

func TestSyncRejectsConflictingModes(t *testing.T) {
	t.Setenv("DOTFILES_LOG", filepath.Join(t.TempDir(), "sync.log"))
	if status := Run([]string{"sync", "--quick", "--extensive", "--dry-run"}); status != exitUsage {
		t.Fatalf("conflicting modes returned %d, want usage error", status)
	}
}
