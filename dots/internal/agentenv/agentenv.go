// Package agentenv detects whether the current process runs inside an AI agent harness.
package agentenv

import (
	"os"
	"slices"
)

// Harness identifies one AI agent harness.
type Harness string

// Harnesses that Detected can report.
const (
	ClaudeCode Harness = "claude-code"
	Codex      Harness = "codex"
	GeminiCLI  Harness = "gemini-cli"
	Cursor     Harness = "cursor"
	Zed        Harness = "zed"
)

const (
	zedTerminalProgram = "zed"
	zedAgentPager      = "cat"
)

type marker struct {
	harness  Harness
	variable string
}

var markers = []marker{
	{harness: ClaudeCode, variable: "CLAUDECODE"},
	{harness: Codex, variable: "CODEX_CI"},
	{harness: GeminiCLI, variable: "GEMINI_CLI"},
	{harness: Cursor, variable: "CURSOR_AGENT"},
}

// Detected lists the agent harnesses that the environment identifies.
//
// Claude Code, Codex, Gemini CLI, and Cursor each set one marker variable.
// The Zed agent terminal sets TERM_PROGRAM=zed and PAGER=cat. The result is
// empty when the process does not run inside an agent harness.
//
// Example:
//
//	if slices.Contains(agentenv.Detected(), agentenv.Cursor) {
//		return nil
//	}
func Detected() []Harness {
	var harnesses []Harness

	for _, entry := range markers {
		if os.Getenv(entry.variable) != "" {
			harnesses = append(harnesses, entry.harness)
		}
	}

	zedTerminal := os.Getenv("TERM_PROGRAM") == zedTerminalProgram
	if zedTerminal && os.Getenv("PAGER") == zedAgentPager {
		harnesses = append(harnesses, Zed)
	}

	return harnesses
}

// Active reports whether the process runs inside any agent harness.
//
// Active returns true when Detected reports at least one harness.
//
// Example:
//
//	if agentenv.Active() {
//		return refuse()
//	}
func Active() bool {
	return len(Detected()) > 0
}

// ActiveExcept reports whether the process runs inside an agent harness that
// is not in excluded.
//
// Policies that allow some harnesses pass those harnesses as excluded.
//
// Example:
//
//	if agentenv.ActiveExcept(agentenv.Cursor) {
//		return refuse()
//	}
func ActiveExcept(excluded ...Harness) bool {
	for _, harness := range Detected() {
		if !slices.Contains(excluded, harness) {
			return true
		}
	}

	return false
}
