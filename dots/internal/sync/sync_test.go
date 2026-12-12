package sync

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func TestRunExitsWhenSyncLockIsHeld(t *testing.T) {
	homeDirectory := t.TempDir()
	dotfilesDirectory := filepath.Join(homeDirectory, ".dotfiles")
	logPath := filepath.Join(homeDirectory, ".cache", "dotfiles", "sync.log")
	lockPath := filepath.Join(homeDirectory, ".cache", "dotfiles_sync.flock")

	t.Setenv("HOME", homeDirectory)
	t.Setenv("DOTDOTFILES", dotfilesDirectory)
	t.Setenv("DOTFILES_LOG", logPath)

	if err := os.MkdirAll(filepath.Dir(lockPath), 0o755); err != nil {
		t.Fatalf("creating lock directory: %v", err)
	}

	lockFile, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o666)
	if err != nil {
		t.Fatalf("opening lock file: %v", err)
	}
	defer lockFile.Close()

	if err := syscall.Flock(int(lockFile.Fd()), syscall.LOCK_EX); err != nil {
		t.Fatalf("holding sync lock: %v", err)
	}

	err = Run(
		t.Context(),
		Options{
			QuickMode:      true,
			SkipGit:        true,
			SkipNetwork:    true,
			SkipCursorSync: true,
			UseDefaults:    true,
		},
	)
	if !errors.Is(err, ErrSyncAlreadyRunning) {
		t.Fatalf("Run returned %v, want ErrSyncAlreadyRunning", err)
	}

	logBytes, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("reading sync log: %v", err)
	}

	logContent := string(logBytes)
	if !strings.Contains(logContent, "Another sync is running. This sync did not run.") {
		t.Fatalf("sync log did not contain lock skip message:\n%s", logContent)
	}

	if strings.Contains(logContent, "Dotfiles sync started") {
		t.Fatalf("sync log entered main sync pipeline while lock was held:\n%s", logContent)
	}

	notificationPath := filepath.Join(homeDirectory, ".cache", "dotfiles", "notifications")
	if _, err := os.Stat(notificationPath); !os.IsNotExist(err) {
		t.Fatalf("notification file exists after lock skip: %v", err)
	}

	if err := syscall.Flock(int(lockFile.Fd()), syscall.LOCK_UN); err != nil {
		t.Fatalf("releasing sync lock: %v", err)
	}

	if err := Run(t.Context(), Options{DryRun: true}); err != nil {
		t.Fatalf("sync after lock release: %v", err)
	}
}
