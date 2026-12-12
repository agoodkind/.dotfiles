package zshstartup_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"goodkind.io/.dotfiles/internal/cli"
)

func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == "lock-busy" {
		os.Exit(cli.Main())
	}

	os.Exit(m.Run())
}

func TestDispatchBannerRequiresLiveLock(t *testing.T) {
	cache := t.TempDir()
	dir := filepath.Join(cache, "dotfiles", "dispatch.lock")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(dir, "status"), []byte("weekly"), 0o600); err != nil {
		t.Fatal(err)
	}

	lock, err := os.Create(filepath.Join(cache, "dotfiles", "dispatch.flock"))
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()

	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}

	t.Setenv("DOTS_BINARY", binary)
	t.Setenv("XDG_CACHE_HOME", cache)
	t.Setenv("HOME", t.TempDir())
	check := func(want bool) {
		t.Helper()
		output, err := exec.Command("zsh", "-f", "testdata/banner.zsh").CombinedOutput()
		if err != nil || strings.Contains(string(output), "weekly update running") != want {
			t.Fatalf("expected weekly banner %v, got %q and %v", want, output, err)
		}
	}

	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		t.Fatal(err)
	}

	check(true)
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_UN); err != nil {
		t.Fatal(err)
	}

	check(false)
}
