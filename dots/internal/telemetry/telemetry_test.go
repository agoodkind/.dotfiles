package telemetry

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestKnownLogPathsHonorsDotfilesDispatchLog confirms KnownLogPaths reports
// the dispatch process's real log path when DOTFILES_DISPATCH_LOG names it,
// rather than reconstructing a default that can point somewhere else. Dispatch
// resolves its own log path from config, not from this default, so the
// default is only a fallback for when no dispatch process is running.
func TestKnownLogPathsHonorsDotfilesDispatchLog(t *testing.T) {
	homeDirectory := t.TempDir()
	t.Setenv("HOME", homeDirectory)
	t.Setenv("XDG_CACHE_HOME", filepath.Join(homeDirectory, ".cache"))

	configured := filepath.Join(homeDirectory, "elsewhere", "dispatch.log")
	t.Setenv("DOTFILES_DISPATCH_LOG", configured)

	paths := KnownLogPaths()
	if paths[0] != configured {
		t.Fatalf("KnownLogPaths()[0] = %s, want %s", paths[0], configured)
	}
}

// TestKnownLogPathsFallsBackWithoutDotfilesDispatchLog confirms the default
// construction still applies when no dispatch process is running.
func TestKnownLogPathsFallsBackWithoutDotfilesDispatchLog(t *testing.T) {
	homeDirectory := t.TempDir()
	t.Setenv("HOME", homeDirectory)
	cacheDir := filepath.Join(homeDirectory, ".cache")
	t.Setenv("XDG_CACHE_HOME", cacheDir)
	t.Setenv("DOTFILES_DISPATCH_LOG", "")

	paths := KnownLogPaths()
	want := filepath.Join(cacheDir, "dotfiles", "dispatch.log")
	if paths[0] != want {
		t.Fatalf("KnownLogPaths()[0] = %s, want %s", paths[0], want)
	}
}

func TestNotifyWritesTimestampedNotification(t *testing.T) {
	homeDirectory := t.TempDir()
	logPath := filepath.Join(homeDirectory, ".cache", "dotfiles", "sync.log")
	notificationPath := filepath.Join(homeDirectory, ".cache", "dotfiles", "notifications")

	t.Setenv("HOME", homeDirectory)

	const runID = "0123456789abcdef0123456789abcdef"
	if err := Notify("warn", "sync failed", logPath, runID); err != nil {
		t.Fatalf("writing notification: %v", err)
	}

	notificationBytes, err := os.ReadFile(notificationPath)
	if err != nil {
		t.Fatalf("reading notification: %v", err)
	}

	notificationLine := strings.TrimSpace(string(notificationBytes))
	parts := strings.SplitN(notificationLine, "|", 5)
	if len(parts) != 5 {
		t.Fatalf("notification line has %d fields, want 5: %q", len(parts), notificationLine)
	}

	if _, err := time.Parse(displayTimestampFormat, parts[0]); err != nil {
		t.Fatalf("parsing notification timestamp %q: %v", parts[0], err)
	}

	if parts[1] != "warn" {
		t.Fatalf("notification level = %q, want warn", parts[1])
	}

	if parts[2] != logPath {
		t.Fatalf("notification log path = %q, want %q", parts[2], logPath)
	}

	if parts[3] != runID {
		t.Fatalf("notification run id = %q, want %q", parts[3], runID)
	}

	if parts[4] != "sync failed" {
		t.Fatalf("notification message = %q, want sync failed", parts[4])
	}
}

func TestRedirectedSectionUsesNoninteractiveLogging(t *testing.T) {
	dir := t.TempDir()
	devNull, err := os.OpenFile(os.DevNull, os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer devNull.Close()

	file, err := os.CreateTemp(dir, "output")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()

	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	defer writer.Close()

	for _, output := range []*os.File{devNull, file, writer} {
		logPath := filepath.Join(dir, filepath.Base(output.Name())+".log")
		logger, err := newLogger(logPath, output)
		if err != nil {
			t.Fatal(err)
		}

		done := logger.SectionContext(t.Context(), "Updating git repo")
		done()
		if err := logger.Close(); err != nil {
			t.Fatal(err)
		}

		data, err := os.ReadFile(logPath)
		if err != nil {
			t.Fatal(err)
		}

		if !strings.Contains(string(data), `"level_label":"INFO"`) ||
			!strings.Contains(string(data), `"msg":"Updating git repo"`) {
			t.Errorf("expected noninteractive section for %s, got %s", output.Name(), data)
		}
	}
}

func TestInteractiveSectionCompletesImmediately(t *testing.T) {
	var output strings.Builder
	logger := &Logger{stdout: &output, interactive: true}
	done := logger.SectionContext(t.Context(), "Updating git repo")
	done()
	logger.Info("Next step")
	want := colorBlue + "Updating git repo" + colorReset + "\ninfo Next step"
	if !strings.Contains(output.String(), want) {
		t.Fatalf("expected a colored heading followed by the next step, got %q", output.String())
	}
}

func TestLoggerEmitsCorrelationIDsToFile(t *testing.T) {
	logPath := filepath.Join(t.TempDir(), "sync.log")
	logger, err := NewLogger(logPath)
	if err != nil {
		t.Fatalf("creating logger: %v", err)
	}

	ctx := WithRun(t.Context())
	wantTrace := RunID(ctx)
	logger.InfoContext(ctx, "correlated run line")
	logger.Close()

	data, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("reading log file: %v", err)
	}

	var found map[string]any

	for line := range strings.SplitSeq(strings.TrimSpace(string(data)), "\n") {
		var record map[string]any
		if err := json.Unmarshal([]byte(line), &record); err != nil {
			continue
		}

		if record["msg"] == "correlated run line" {
			found = record
			break
		}
	}

	if found == nil {
		t.Fatalf("log line not found in:\n%s", data)
	}

	if got, _ := found["trace_id"].(string); got != wantTrace {
		t.Fatalf("trace_id = %q, want %q", got, wantTrace)
	}

	if got, _ := found["span_id"].(string); len(got) != 16 {
		t.Fatalf("span_id = %q, want 16 hex chars", got)
	}
}

func TestWithRunMintsStableRunID(t *testing.T) {
	base := WithRun(t.Context())
	id := RunID(base)
	if len(id) != 32 {
		t.Fatalf("run id %q has length %d, want 32 hex chars", id, len(id))
	}

	if got := RunID(WithRun(base)); got != id {
		t.Fatalf("WithRun re-minted the run id: %q != %q", got, id)
	}

	if RunID(t.Context()) != "" {
		t.Fatal("RunID returned non-empty for a context without a run")
	}
}

func TestSuppressInteractiveRawLine(t *testing.T) {
	tests := []struct {
		line string
		want bool
	}{
		{line: "go: downloading charm.land/bubbles/v2 v2.1.0", want: true},
		{line: "go: finding module for package example.com/foo", want: true},
		{line: "Already up to date.", want: false},
	}

	for _, test := range tests {
		if got := suppressInteractiveRawLine(test.line); got != test.want {
			t.Fatalf("suppressInteractiveRawLine(%q) = %v, want %v", test.line, got, test.want)
		}
	}
}
