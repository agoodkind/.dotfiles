package workspace

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestNeovimMaintenance(t *testing.T) {
	if _, err := exec.LookPath("nvim"); err != nil {
		t.Skip("Neovim must be available to run the headless maintenance script")
	}

	for _, test := range []struct {
		name      string
		failure   string
		lastStage string
	}{
		{"waits for all tasks", "", "update"},
		{"reports plugin errors", "plugin", "plugins"},
		{"reports failed installs", "install", "install"},
		{"reports failed updates", "update", "update"},
	} {
		t.Run(
			test.name,
			func(t *testing.T) {
				home := t.TempDir()
				t.Setenv("HOME", home)
				t.Setenv("NVIM_APPNAME", "nvim")
				t.Setenv("FAIL_TASK", test.failure)
				t.Setenv("VIMINIT", "")
				t.Setenv("EXINIT", "")

				for _, kind := range []string{"CONFIG", "DATA", "STATE", "CACHE"} {
					t.Setenv("XDG_"+kind+"_HOME", filepath.Join(home, kind))
				}

				config := filepath.Join(home, "CONFIG", "nvim")
				if err := os.MkdirAll(config, 0o700); err != nil {
					t.Fatal(err)
				}

				fixture, err := filepath.Abs("testdata/neovim-sync.lua")
				if err != nil {
					t.Fatal(err)
				}

				if err := os.Symlink(fixture, filepath.Join(config, "init.lua")); err != nil {
					t.Fatal(err)
				}

				err = UpdateNeovimPlugins(t.Context(), nil)
				if (err != nil) != (test.failure != "") {
					t.Fatalf("unexpected Neovim result: %v", err)
				}

				stage, err := os.ReadFile(filepath.Join(home, "result"))
				if err != nil || strings.TrimSpace(string(stage)) != test.lastStage {
					t.Fatalf("last completed task = %q, %v, want %q", stage, err, test.lastStage)
				}
			},
		)
	}
}

func TestNeovimPreservesCloneAndRecoveryFiles(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, "data"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, "state"))
	t.Setenv("PATH", home)

	files := []string{
		"nvim",
		"data/nvim/lazy/example.cloning",
		"data/nvim/lazy/example/download",
		"state/nvim/swap/edit.swp",
	}
	for _, file := range files {
		path := filepath.Join(home, file)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}

		if err := os.WriteFile(path, []byte("active"), 0o700); err != nil {
			t.Fatal(err)
		}
	}

	err := UpdateNeovimPlugins(t.Context(), nil)
	if err == nil || !strings.Contains(err.Error(), "example.cloning") {
		t.Fatalf("expected the clone path in the error, got %v", err)
	}

	for _, file := range files {
		data, err := os.ReadFile(filepath.Join(home, file))
		if err != nil || string(data) != "active" {
			t.Fatalf("%s changed: %q, %v", file, data, err)
		}
	}
}
