package cli_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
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

func TestLoginGroupsMatchingNotifications(t *testing.T) {
	home := t.TempDir()
	root, err := filepath.Abs(filepath.Join("..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}

	cacheDirectory := filepath.Join(home, ".cache", "dotfiles")
	if err := os.MkdirAll(cacheDirectory, 0o755); err != nil {
		t.Fatal(err)
	}

	logPath := filepath.Join(cacheDirectory, "sync.log")
	if err := os.WriteFile(logPath, nil, 0o600); err != nil {
		t.Fatal(err)
	}

	notifications := strings.Join(
		[]string{
			"2026-12-13 17:40:05|info|" + logPath + "|aaaaaaaaaaaa1111|Dry run | 100% done",
			"2026-12-13 17:40:06|info|" + logPath + "|bbbbbbbbbbbb2222|Dry run | 100% done",
			"2026-12-13 18:02:00|error|" + logPath + "||Sync failed",
			"2026-12-13 19:11:18|info|" + logPath + "|cccccccccccc3333|Dry run | 100% done",
		},
		"\n",
	) + "\n"
	notificationPath := filepath.Join(cacheDirectory, "notifications")
	if err := os.WriteFile(notificationPath, []byte(notifications), 0o600); err != nil {
		t.Fatal(err)
	}

	cmd := exec.Command("zsh", "-f", "testdata/dispatch.zsh", "display")
	cmd.Env = append(os.Environ(), "HOME="+home, "DOTDOTFILES="+root)
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("displaying notifications: %v\n%s", err, output)
	}

	colors := regexp.MustCompile(`\x1b\[[0-9;]*m`)
	got := colors.ReplaceAllString(string(output), "")
	want := strings.Join(
		[]string{
			"↻ Dry run | 100% done (3 runs)",
			"  • 2026-12-13 17:40  #aaaaaaaaaaaa #bbbbbbbbbbbb",
			"  • 2026-12-13 19:11  #cccccccccccc",
			"  log: " + logPath,
			"✗ Sync failed",
			"  • 2026-12-13 18:02",
			"  log: " + logPath,
		},
		"\n",
	) + "\n"
	if got != want {
		t.Fatalf("notifications =\n%s\nwant\n%s", got, want)
	}
}
