package compilation

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestCompileZshFiles(t *testing.T) {
	root := t.TempDir()
	t.Setenv("XDG_DATA_HOME", root)

	required := filepath.Join(root, "zshrc")
	err := CompileZshFiles(t.Context(), root, nil)
	if !errors.Is(err, os.ErrNotExist) || !strings.Contains(err.Error(), required) {
		t.Fatalf("expected a missing zshrc directory error, got %v", err)
	}

	for _, dir := range []string{"zshrc", "home", "bin"} {
		if err := os.Mkdir(filepath.Join(root, dir), 0o700); err != nil {
			t.Fatal(err)
		}
	}

	source := filepath.Join(root, "home", ".zshrc")
	if err := os.WriteFile(source, []byte(compileScript), 0o600); err != nil {
		t.Fatal(err)
	}

	t.Run(
		"missing compiler",
		func(t *testing.T) {
			t.Setenv("PATH", root)
			err := CompileZshFiles(t.Context(), root, nil)
			if !errors.Is(err, exec.ErrNotFound) || !strings.Contains(err.Error(), source) {
				t.Fatalf("expected a compiler error for %s, got %v", source, err)
			}
		},
	)

	if err := CompileZshFiles(t.Context(), root, nil); err != nil {
		t.Fatalf("compiling without Zinit: %v", err)
	}

	if _, err := os.Stat(source + ".zwc"); err != nil {
		t.Fatalf("checking compiled .zshrc: %v", err)
	}
}
