package macos

import (
	"bytes"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"goodkind.io/.dotfiles/internal/freshsmoke"
)

func TestFreshMacMissingSettingsPassStrictSmoke(t *testing.T) {
	var output bytes.Buffer
	previous := slog.Default()
	t.Cleanup(func() { slog.SetDefault(previous) })
	slog.SetDefault(slog.New(slog.NewTextHandler(&output, nil)))

	installer := Installer{deps: NewRealDeps()}
	setting := preference{domain: "io.goodkind.dotfiles.bootstrap.test", key: "MissingPreference"}
	matches, err := installer.preferenceMatches(t.Context(), setting)
	if err != nil || matches {
		t.Fatalf("expected a missing preference, got match %v and error %v", matches, err)
	}

	_, err = installer.deps.Files.ReadFile(filepath.Join(t.TempDir(), "sudo_local"))
	if !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected a missing optional file, got %v", err)
	}

	if err := freshsmoke.AssertNoStrictWarnings(output.String()); err != nil {
		t.Fatalf("fresh preference checks: %v\n%s", err, output.String())
	}
}
