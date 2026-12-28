package freshsmoke

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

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
