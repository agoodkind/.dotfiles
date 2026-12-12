package cli

import (
	"context"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	syncer "goodkind.io/.dotfiles/internal/sync"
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

func TestInstallFlagsSelectSyncOptions(t *testing.T) {
	var got syncer.Options
	cmd, _ := newApplyCmd(
		"install",
		"",
		func(_ context.Context, options syncer.Options) error {
			got = options

			return nil
		},
	)
	cmd.SetArgs([]string{"-d", "--extensive", "--skip-git", "--skip-network", "--strict"})
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}

	want := syncer.Options{
		Mode:        syncer.Extensive,
		UseDefaults: true,
		SkipGit:     true,
		SkipNetwork: true,
		StrictMode:  true,
	}
	if got != want {
		t.Fatalf("install options = %+v, want %+v", got, want)
	}
}
