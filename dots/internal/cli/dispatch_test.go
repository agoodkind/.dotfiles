package cli_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"goodkind.io/.dotfiles/internal/cli"
)

func TestDispatchFailureOnNextLogin(t *testing.T) {
	home := t.TempDir()
	root, err := filepath.Abs(filepath.Join("..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}

	logPath := filepath.Join(home, "dots.log")
	t.Setenv("HOME", home)
	t.Setenv("DOTDOTFILES", home)
	t.Setenv("DOTFILES_CONFIG_DIR", filepath.Join(root, "config"))
	t.Setenv("DOTFILES_LOG", logPath)
	t.Setenv("DOTFILES_DISPATCH_LOG", "")
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, ".cache"))

	if status := cli.Run([]string{"dispatch", "zwc-recompile"}); status != 1 {
		t.Fatalf("dispatch returned %d for missing Zsh files", status)
	}

	for _, mode := range []string{"display", "bootstrap"} {
		cmd := exec.Command("zsh", "-f", "testdata/dispatch.zsh", mode)
		cmd.Env = append(os.Environ(), "DOTDOTFILES="+root)
		output, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("checking %s: %v\n%s", mode, err, output)
		}

		if mode == "display" {
			if strings.Count(string(output), "zwc-recompile") != 1 ||
				!strings.Contains(string(output), logPath) {
				t.Fatalf("expected one worker failure with a log path: %s", output)
			}
		} else if !strings.Contains(string(output), "bootstrap.log") {
			t.Fatalf("expected bootstrap failure details: %s", output)
		}
	}
}
