package sync

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == "recover-checkout" {
		if err := RecoverCheckout(context.Background()); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}

		os.Exit(0)
	}

	os.Exit(m.Run())
}

func TestRecoverCheckout(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("DOTFILES_LOG", filepath.Join(home, "sync.log"))
	t.Setenv("XDG_CACHE_HOME", home)
	origin := newSyncTestRepo(t)
	runSyncTestGit(t, origin, "branch", "-M", "main")
	repo := filepath.Join(home, "repo")
	runSyncTestGit(t, home, "clone", origin, repo)
	t.Setenv("DOTDOTFILES", repo)
	t.Setenv("DOTFILES_CONFIG_DIR", filepath.Join("..", "..", "..", "config"))
	t.Setenv("DOTS_SYNC_REVISION", "")

	if err := os.WriteFile(filepath.Join(origin, "fixed"), nil, 0o600); err != nil {
		t.Fatal(err)
	}

	runSyncTestGit(t, origin, "add", "fixed")
	runSyncTestGit(t, origin, "commit", "-m", "Repair the build")

	logger, _, err := openSyncLogger()
	if err != nil {
		t.Fatal(err)
	}
	defer logger.Close()

	lock, err := acquireSyncLock(t.Context(), logger, false)
	if err != nil {
		t.Fatal(err)
	}

	if err := RecoverCheckout(t.Context()); !errors.Is(err, ErrSyncAlreadyRunning) {
		t.Fatalf("recovery under a busy lock: %v", err)
	}

	if err := lock.Close(); err != nil {
		t.Fatal(err)
	}

	bootstrap, err := filepath.Abs("../../bootstrap-go.sh")
	if err != nil {
		t.Fatal(err)
	}

	if err := os.Mkdir(filepath.Join(repo, "dots"), 0o700); err != nil {
		t.Fatal(err)
	}

	if err := os.Symlink(bootstrap, filepath.Join(repo, "dots", "bootstrap-go.sh")); err != nil {
		t.Fatal(err)
	}

	compiler, err := os.ReadFile("testdata/recovery-go.sh")
	if err != nil {
		t.Fatal(err)
	}

	goBinary := filepath.Join(home, "go")
	if err := os.WriteFile(goBinary, compiler, 0o700); err != nil {
		t.Fatal(err)
	}

	t.Setenv("GO_BINARY", goBinary)

	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}

	cached := filepath.Join(home, "dots")
	if err := os.Symlink(executable, cached); err != nil {
		t.Fatal(err)
	}

	t.Setenv("DOTS_BINARY", cached)
	t.Setenv("DOTS_BINARY_DIR", home)

	cmd := exec.CommandContext(
		t.Context(),
		"bash",
		"../freshsmoke/testdata/run_bootstrap_func.sh",
		bootstrap,
		"run_dots_go_command",
		"dispatch",
		"updater",
	)
	output, err := cmd.CombinedOutput()
	if err != nil || strings.Count(string(output), "Rebuilt command: dispatch updater") != 1 {
		t.Fatalf("running recovered dispatch: %v\n%s", err, output)
	}

	if _, err := os.Stat(revisionMarker()); !os.IsNotExist(err) {
		t.Fatalf("recovery recorded a sync before applying changes: %v", err)
	}

	if err := RecoverCheckout(t.Context()); !errors.Is(err, errRecoveryUnchanged) {
		t.Fatalf("repeat recovery without new commits: %v", err)
	}
}
