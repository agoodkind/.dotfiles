package workspace

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"goodkind.io/.dotfiles/internal/util"
)

func zinitTestHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, "data with spaces"))
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_COUNT", "0")
	t.Setenv("GIT_ALLOW_PROTOCOL", "file")

	return util.ZinitDir()
}

func zinitTestFile(t *testing.T, name string, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(name, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func checkZinitTestFile(t *testing.T, name, want string) {
	t.Helper()
	if got, err := os.ReadFile(name); err != nil || string(got) != want {
		t.Fatalf("%s = %q, %v, want %q", name, got, err, want)
	}
}

func zinitTestGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "git", args...)
	cmd.Dir = dir
	cmd.Env = zinitEnv()
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

// Restrict Git to a local repository and use the same clone command as sync.
func zinitTestRemote(t *testing.T, filename string) {
	t.Helper()
	remote := t.TempDir()
	zinitTestGit(t, remote, "init", "--initial-branch=main")
	fixture, err := os.ReadFile(filepath.Join("testdata", "zinit.zsh"))
	if err != nil {
		t.Fatal(err)
	}

	zinitTestFile(t, filepath.Join(remote, filename), string(fixture))
	zinitTestGit(t, remote, "add", filename)
	zinitTestGit(
		t,
		remote,
		"-c",
		"user.name=Test",
		"-c",
		"user.email=test@example.com",
		"commit",
		"-m",
		"Install Zinit",
	)
	t.Setenv("GIT_CONFIG_COUNT", "1")
	t.Setenv("GIT_CONFIG_KEY_0", "url."+remote+".insteadOf")
	t.Setenv("GIT_CONFIG_VALUE_0", zinitURL+".git")
}

func TestInstallZinitMigratesOnceAndPreservesChanges(t *testing.T) {
	if _, err := exec.LookPath("zsh"); err != nil {
		t.Skip("Zsh must be available to check Zinit syntax")
	}

	dir := zinitTestHome(t)
	parent := filepath.Dir(dir)
	plugin := filepath.Join(parent, "plugins", "local", "plugin")
	zinitTestFile(t, plugin, "custom plugin")
	zinitTestFile(t, filepath.Join(dir, zinitTagFileName), "v3.17.1\n")
	zinitTestFile(t, filepath.Join(dir, zinitScriptFileName), "modified archive")
	zinitTestRemote(t, zinitScriptFileName)

	if err := InstallZinit(t.Context(), true, nil); err != nil {
		t.Fatal(err)
	}

	backups, err := filepath.Glob(filepath.Join(parent, "zinit-backup-*", "zinit.git"))
	if err != nil || len(backups) != 1 {
		t.Fatalf("expected a single backup, got %v, %v", backups, err)
	}

	checkZinitTestFile(t, filepath.Join(backups[0], zinitScriptFileName), "modified archive")
	checkZinitTestFile(t, plugin, "custom plugin")

	t.Setenv("GIT_CONFIG_COUNT", "0")
	if err := InstallZinit(t.Context(), true, nil); err != nil {
		t.Fatal(err)
	}

	if err := InstallZinit(t.Context(), false, nil); err != nil {
		t.Fatal(err)
	}

	script := filepath.Join(dir, zinitScriptFileName)
	zinitTestFile(t, script, "local edit")
	if err := InstallZinit(t.Context(), false, nil); !errors.Is(err, errZinitDirty) {
		t.Fatalf("expected a local change error, got %v", err)
	}

	checkZinitTestFile(t, script, "local edit")

	zinitTestGit(t, dir, "branch", "--unset-upstream")
	if err := InstallZinit(t.Context(), true, nil); !errors.Is(err, errZinitUpstream) {
		t.Fatalf("expected an upstream error, got %v", err)
	}

	zinitTestGit(t, dir, "remote", "set-url", "origin", "https://example.com/other.git")
	if err := InstallZinit(t.Context(), true, nil); !errors.Is(err, errZinitOrigin) {
		t.Fatalf("expected an origin error, got %v", err)
	}

	checkZinitTestFile(t, script, "local edit")
}

func TestInstallZinitRejectsUnknownOrNestedInstall(t *testing.T) {
	dir := zinitTestHome(t)
	script := filepath.Join(dir, zinitScriptFileName)
	zinitTestFile(t, script, "local installation")
	if err := InstallZinit(t.Context(), true, nil); !errors.Is(err, errZinitUnknown) {
		t.Fatalf("expected unknown installation error, got %v", err)
	}

	checkZinitTestFile(t, script, "local installation")

	zinitTestFile(t, filepath.Join(os.Getenv("HOME"), ".git"), "gitdir: worktree\n")
	t.Setenv("XDG_DATA_HOME", filepath.Join(os.Getenv("HOME"), "other"))
	if err := InstallZinit(t.Context(), true, nil); !errors.Is(err, errZinitNested) {
		t.Fatalf("expected nested checkout error, got %v", err)
	}
}

func TestZinitMigrationFailuresPreserveArchive(t *testing.T) {
	dir := zinitTestHome(t)
	script := filepath.Join(dir, zinitScriptFileName)
	zinitTestFile(t, script, "original")
	zinitTestFile(t, filepath.Join(dir, zinitTagFileName), "v3.17.1\n")
	zinitTestRemote(t, "not-zinit.zsh")
	if err := InstallZinit(t.Context(), true, nil); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected a missing script error, got %v", err)
	}

	checkZinitTestFile(t, script, "original")

	zinitTestRemote(t, zinitScriptFileName)
	fixture, err := os.ReadFile(filepath.Join("testdata", "remove-zinit-stage.sh"))
	if err != nil {
		t.Fatal(err)
	}

	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "zsh"), fixture, 0o700); err != nil {
		t.Fatal(err)
	}

	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	err = InstallZinit(t.Context(), true, nil)
	var rename *os.LinkError
	if !errors.As(err, &rename) || rename.New != dir || !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected a rename error, got %v", err)
	}

	checkZinitTestFile(t, script, "original")
}

func TestZinitUpdateAndCompile(t *testing.T) {
	if _, err := exec.LookPath("zsh"); err != nil {
		t.Skip("Zsh must be available to run the plugin update script")
	}

	fixture, err := os.ReadFile(filepath.Join("testdata", "zinit.zsh"))
	if err != nil {
		t.Fatal(err)
	}

	const (
		update = "update --all --quiet\n"
		both   = update + "compile --all\n"
	)

	for _, tc := range []struct {
		name, updateExit, compileExit, calls string
		compiled                             bool
		wantExit                             int
	}{
		{"current", "0", "0", update, true, 0},
		{"missing compiled file", "0", "0", both, false, 0},
		{"update failure", "7", "0", update, false, 7},
		{"compile failure", "0", "8", both, false, 8},
	} {
		t.Run(
			tc.name,
			func(t *testing.T) {
				dir := zinitTestHome(t)
				dump := filepath.Join(os.Getenv("HOME"), ".zcompdump")
				zinitTestFile(t, dump, "interactive cache")
				t.Setenv("UPDATE_EXIT", tc.updateExit)
				t.Setenv("COMPILE_EXIT", tc.compileExit)
				zinitTestFile(t, filepath.Join(dir, zinitScriptFileName), string(fixture))
				source := filepath.Join(filepath.Dir(dir), "plugins", "example", "test.plugin.zsh")
				zinitTestFile(t, source, "# plugin\n")
				if tc.compiled {
					zinitTestFile(t, source+".zwc", "compiled")
				}

				err := UpdateZinitPlugins(t.Context(), nil)
				var exit *exec.ExitError
				if tc.wantExit == 0 {
					if err != nil {
						t.Fatal(err)
					}
				} else if !errors.As(err, &exit) || exit.ExitCode() != tc.wantExit {
					t.Fatalf("expected exit %d, got %v", tc.wantExit, err)
				}

				checkZinitTestFile(t, dump, "interactive cache")
				checkZinitTestFile(t, filepath.Join(os.Getenv("HOME"), "calls"), tc.calls)
			},
		)
	}
}
