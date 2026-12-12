package cli_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"goodkind.io/.dotfiles/internal/cli"
)

func TestPerfRejectsUnexpectedArgumentsBeforeArmingZprof(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("DOTFILES_LOG", filepath.Join(home, "dots.log"))
	marker := filepath.Join(home, ".zsh_profile_next")

	for _, args := range [][]string{
		{"perf", "arm-zprof", "typo"},
		{"perf", "arm-zprof", "--unknown"},
		{"perf", "history", "typo", "--json"},
		{"perf", "history", "--last=typo"},
	} {
		if code := cli.Run(args); code != 2 {
			t.Errorf("%v returned %d, want usage error", args, code)
		}
	}

	if code := cli.Run([]string{"perf", "arm-zprof", "--help"}); code != 0 {
		t.Fatalf("arm-zprof help returned %d", code)
	}

	if _, err := os.Stat(marker); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("invalid arguments or help armed the profiler: %v", err)
	}

	if code := cli.Run([]string{"perf", "arm-zprof"}); code != 0 {
		t.Fatalf("arm-zprof returned %d", code)
	}

	if _, err := os.Stat(marker); err != nil {
		t.Fatalf("arm-zprof did not create the marker: %v", err)
	}
}
