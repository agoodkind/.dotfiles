package freshsmoke

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestInstallationGuards(t *testing.T) {
	root, err := filepath.Abs("../../..")
	if err != nil {
		t.Fatal(err)
	}

	bin := filepath.Join(t.TempDir(), "bin with spaces")
	if err := os.Mkdir(bin, 0o700); err != nil {
		t.Fatal(err)
	}

	for _, name := range []string{"dots", "curl"} {
		script, err := filepath.Abs("testdata/guard-" + name + ".sh")
		if err != nil {
			t.Fatal(err)
		}

		if err := os.Symlink(script, filepath.Join(bin, name)); err != nil {
			t.Fatal(err)
		}
	}

	t.Setenv("HOME", t.TempDir())
	t.Setenv("DOTDOTFILES", root)
	t.Setenv("DOTS_BINARY_DIR", bin)
	t.Setenv("DOTS_BINARY", "")
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	t.Setenv("SWITCH_TO_DEVELOPMENT", "1")

	install := filepath.Join(root, "install.sh")
	check := filepath.Join(root, "dots", "bootstrap-go.sh")
	executable := filepath.Join(bin, "dots")
	const tag = "202612270000-1-abcdef0"
	const refusal = "Refusing to replace"

	run := func(version string, success bool, want string, args ...string) {
		t.Helper()
		t.Setenv("TEST_VERSION", version)
		command := exec.CommandContext(t.Context(), "bash", args...)
		output, err := command.CombinedOutput()
		if (err == nil) != success || !strings.Contains(string(output), want) {
			t.Fatalf("%s with %v: expected %q, got %v: %s", version, args, want, err, output)
		}
	}

	for _, version := range []string{tag, "unknown"} {
		run(version, false, refusal, check, "--check-development", executable, "environment", "1")
	}

	run(tag, true, "allowed", check, "--check-development", executable, "command line", "1")
	run("dev-"+tag, true, "allowed", check, "--check-development", executable)
	run("dev", false, refusal, install)
	run("unknown", false, refusal, install)
	run(tag, false, "Test download started", install)

	if err := os.WriteFile(filepath.Join(bin, ".dots.release"), nil, 0o600); err != nil {
		t.Fatal(err)
	}

	run(tag, true, "ran install", install)
	run("dev-"+tag, false, refusal, install)
	run("dev-"+tag, false, "Test download started", install, "--switch-to-release")
}

func TestSyncRunsInstalledDots(t *testing.T) {
	root, err := filepath.Abs("../../..")
	if err != nil {
		t.Fatal(err)
	}

	binary, err := filepath.Abs("testdata/saved-dots.sh")
	if err != nil {
		t.Fatal(err)
	}

	command := exec.CommandContext(
		t.Context(),
		"bash",
		filepath.Join(root, "sync.sh"),
		"--quick",
		"--skip-network",
	)
	command.Env = []string{
		"HOME=" + t.TempDir(),
		"DOTDOTFILES=" + root,
		"DOTS_BINARY=" + binary,
		"PATH=" + t.TempDir(),
		"SAVED_DOTS_STATUS=3",
	}
	output, err := command.CombinedOutput()
	if err == nil || command.ProcessState == nil || command.ProcessState.ExitCode() != 3 {
		t.Fatalf("expected sync.sh to return exit code 3, got %v: %s", err, output)
	}

	if got := strings.TrimSpace(string(output)); got != "saved dots: sync --quick --skip-network" {
		t.Fatalf("unexpected sync command: %s", got)
	}
}
