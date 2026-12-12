package cli_test

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"goodkind.io/.dotfiles/internal/cli"
)

func TestInvalidCommandsStopBeforeAnyWork(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("DOTDOTFILES", filepath.Join(home, ".dotfiles"))
	t.Setenv("DOTFILES_LOG", filepath.Join(home, "dots.log"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, ".cache"))

	for _, args := range [][]string{
		{"unknown"},
		{"sync", "--quick", "typo", "--dry-run"},
		{"sync", "--dry-run", "typo"},
		{"sync", "--", "--dry-run"},
		{"sync", "--quick", "--extensive"},
		{"install", "--quick", "--extensive"},
		{"install", "typo", "-d"},
		{"uninstall", "typo", "--purge-packages"},
		{"refresh-shell-caches", "typo"},
		{"cursor-sync", "typo"},
		{"version", "typo"},
		{"lock-busy", "typo"},
		{"git-hook"},
		{"git-hook", "post-commit"},
		{"git-hook", "reference-transaction"},
		{"recover-checkout", "typo"},
	} {
		if code := cli.Run(args); code != 2 {
			t.Fatalf("dots %v returned %d, want usage error", args, code)
		}
	}

	entries, err := os.ReadDir(home)
	if err != nil || len(entries) != 0 {
		t.Fatalf("invalid commands changed the home directory: %v, error %v", entries, err)
	}
}

func TestInstallHelpSkipsSetupEvenDuringInstall(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	cache := filepath.Join(home, ".cache")
	if err := os.Mkdir(cache, 0o700); err != nil {
		t.Fatal(err)
	}

	lock, err := os.Create(filepath.Join(cache, "dotfiles_install.flock"))
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()

	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		t.Fatal(err)
	}

	for _, args := range [][]string{{"install", "-d", "--help"}, {"help", "install"}} {
		if code := cli.Run(args); code != 0 {
			t.Fatalf("dots %v returned %d", args, code)
		}
	}

	for _, name := range []string{"dotfiles_install.lock", "dotfiles/install.log"} {
		if _, err := os.Stat(filepath.Join(cache, name)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("install help started setup: %s, error %v", name, err)
		}
	}
}

func TestGitHookAcceptsNativeProbe(t *testing.T) {
	for _, flag := range []string{"--check-installation", "--help"} {
		if code := cli.Run([]string{"git-hook", "pre-commit", flag}); code != 0 {
			t.Fatalf("pre-commit %s returned %d", flag, code)
		}
	}
}
