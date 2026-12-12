package tools

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"goodkind.io/.dotfiles/internal/catalog"
	"goodkind.io/.dotfiles/internal/telemetry"
)

func isolatedTools(t *testing.T) (string, *telemetry.Logger) {
	t.Helper()
	home := t.TempDir()
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Fatal(err)
	}

	if err := os.Symlink(bash, filepath.Join(home, "bash")); err != nil {
		t.Fatal(err)
	}

	script, err := os.ReadFile("testdata/tools.sh")
	if err != nil {
		t.Fatal(err)
	}

	for _, command := range []string{"cargo", "gh"} {
		if err := os.WriteFile(filepath.Join(home, command), script, 0o700); err != nil {
			t.Fatal(err)
		}
	}

	t.Setenv("HOME", home)
	t.Setenv("PATH", home)
	t.Setenv("CARGO_HOME", home)
	t.Setenv("GITHUB_ACTIONS", "")
	logger, err := telemetry.NewLogger(filepath.Join(home, "tools.log"))
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() {
		if err := logger.Close(); err != nil {
			t.Error(err)
		}
	})

	return home, logger
}

func TestCustomToolVersions(t *testing.T) {
	for _, test := range []struct {
		name, current, minimum string
		extensive, strict      bool
		want                   string
	}{
		{"install missing", "", "", false, false, "2.0.0"},
		{"meet minimum", "1.0.0", "1.5.0", false, true, "2.0.0"},
		{"keep installed", "1.0.0", "1.0.0", false, false, "1.0.0"},
		{"upgrade in strict mode", "1.0.0", "", true, true, "2.0.0"},
		{"keep newer", "3.0.0", "", true, false, "3.0.0"},
	} {
		t.Run(
			test.name,
			func(t *testing.T) {
				home, logger := isolatedTools(t)
				version := filepath.Join(home, "version")
				if test.current != "" {
					if err := os.Symlink(
						filepath.Join(home, "cargo"),
						filepath.Join(home, "example"),
					); err != nil {
						t.Fatal(err)
					}

					if err := os.WriteFile(version, []byte(test.current), 0o600); err != nil {
						t.Fatal(err)
					}
				}

				entries := []catalog.ToolDeclaration{
					{
						ID:             "example",
						Bin:            "example",
						CrateName:      "example",
						InstallMethod:  "cargo",
						MinimumVersion: test.minimum,
						Version:        "2.0.0",
					},
				}
				if err := runCustomTools(
					t.Context(),
					entries,
					test.strict,
					test.extensive,
					logger,
				); err != nil {
					t.Fatal(err)
				}

				got, err := os.ReadFile(version)
				if err != nil || strings.TrimSpace(string(got)) != test.want {
					t.Fatalf("installed version = %q, %v, want %s", got, err, test.want)
				}
			},
		)
	}
}

func TestInstallFromDirSelectsBinaryBeforeCompletions(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	archive := t.TempDir()
	completions := filepath.Join(archive, "completions")
	if err := os.Mkdir(completions, 0o755); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(
		filepath.Join(completions, "xh.bash"),
		[]byte("completion"),
		0o644,
	); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(archive, "xh"), []byte("executable"), 0o755); err != nil {
		t.Fatal(err)
	}

	if err := installFromDir("xh", archive); err != nil {
		t.Fatal(err)
	}

	got, err := os.ReadFile(filepath.Join(home, ".local", "bin", "xh"))
	if err != nil || string(got) != "executable" {
		t.Fatalf("installed xh contains %q, want executable: %v", got, err)
	}
}

func TestToolInstallRequiresExecutable(t *testing.T) {
	_, logger := isolatedTools(t)
	entries := []catalog.ToolDeclaration{
		{ID: "missing", Bin: "missing", CrateName: "missing", InstallMethod: "cargo"},
	}
	err := runCustomTools(t.Context(), entries, false, false, logger)
	if !errors.Is(err, errMissingBinary) {
		t.Fatalf("expected a missing binary error, got %v", err)
	}
}

func TestToolFailures(t *testing.T) {
	_, logger := isolatedTools(t)
	entries := []catalog.ToolDeclaration{
		{ID: "first", Bin: "one", InstallMethod: "unknown"},
		{ID: "second", Bin: "two", InstallMethod: "unknown"},
	}

	for _, strict := range []bool{false, true} {
		err := runCustomTools(t.Context(), entries, strict, false, logger)
		if err == nil || !strings.Contains(err.Error(), "first") ||
			strings.Contains(err.Error(), "second") == strict {
			t.Fatalf("unexpected failures in strict mode %t: %v", strict, err)
		}
	}
}

func TestGitHubUpgradeChecks(t *testing.T) {
	home, logger := isolatedTools(t)
	skill := filepath.Join(home, "skills", "demo")
	if err := os.MkdirAll(skill, 0o700); err != nil {
		t.Fatal(err)
	}

	doc, err := os.ReadFile("testdata/demo.md")
	if err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(skill, "SKILL.md"), doc, 0o600); err != nil {
		t.Fatal(err)
	}

	entries := []catalog.ToolDeclaration{
		{ID: "extension", Bin: "demo", Repo: "example/gh-demo", InstallMethod: "gh-extension"},
		{
			ID:            "skill",
			Bin:           "demo",
			Repo:          "example/gh-demo",
			InstallMethod: "gh-skill",
			Destinations:  []string{"skills"},
		},
	}
	if err := runCustomTools(t.Context(), entries, false, false, logger); err != nil {
		t.Fatal(err)
	}

	checks := filepath.Join(home, "checks")
	if _, err := os.Stat(checks); !os.IsNotExist(err) {
		t.Fatalf("standard sync checked for GitHub upgrades: %v", err)
	}

	if err := runCustomTools(t.Context(), entries, true, true, logger); err != nil {
		t.Fatal(err)
	}

	got, err := os.ReadFile(checks)
	want := "extension upgrade demo\nskill update demo --all --dir " + filepath.Join(
		home,
		"skills",
	) + "\n"
	if err != nil || string(got) != want {
		t.Fatalf("extensive upgrade checks = %q, %v, want %q", got, err, want)
	}
}
