package sshkey

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"goodkind.io/.dotfiles/internal/telemetry"
)

func newTestLogger(t *testing.T) *telemetry.Logger {
	t.Helper()

	logger, err := telemetry.NewLogger(filepath.Join(t.TempDir(), "dispatch.log"))
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { logger.Close() })

	return logger
}

func TestLoadSkipsShellWithoutAgent(t *testing.T) {
	t.Setenv(agentSocketEnvKey, "")

	err := load(
		t.Context(),
		newTestLogger(t),
		func(args ...string) (string, error) {
			t.Errorf("ssh-add ran without an agent: %q", args)

			return "", nil
		},
	)
	if err != nil {
		t.Fatalf("load without an agent: %v", err)
	}
}

func TestLoadReportsUnreachableAgent(t *testing.T) {
	t.Setenv(agentSocketEnvKey, "/unreachable/agent.sock")

	const diagnostic = "Error connecting to agent: No such file or directory"
	errExit := errors.New("exit status 2")

	err := load(
		t.Context(),
		newTestLogger(t),
		func(...string) (string, error) {
			return diagnostic + "\n", errExit
		},
	)
	if !errors.Is(err, errExit) || !strings.Contains(err.Error(), diagnostic) {
		t.Fatalf("load with an unreachable agent returned %v", err)
	}
}
