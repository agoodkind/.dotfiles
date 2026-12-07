package agentenv_test

import (
	"slices"
	"testing"

	"goodkind.io/.dotfiles/internal/agentenv"
)

func TestDetectedZedRequiresAgentPager(t *testing.T) {
	for _, name := range []string{"CLAUDECODE", "CODEX_CI", "GEMINI_CLI", "CURSOR_AGENT"} {
		t.Setenv(name, "")
	}

	t.Setenv("TERM_PROGRAM", "zed")
	t.Setenv("PAGER", "less")
	if agentenv.Active() {
		t.Fatalf(
			"Detected() = %v, want empty for a Zed terminal without PAGER=cat",
			agentenv.Detected(),
		)
	}

	t.Setenv("PAGER", "cat")
	if !slices.Equal(agentenv.Detected(), []agentenv.Harness{agentenv.Zed}) {
		t.Fatalf("Detected() = %v, want [zed]", agentenv.Detected())
	}
}
