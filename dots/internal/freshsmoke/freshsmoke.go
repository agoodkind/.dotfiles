// Package freshsmoke provides shared assertion helpers for fresh-bootstrap smoke tests.
package freshsmoke

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

// HasCommand reports whether command is findable via [exec.LookPath].
func HasCommand(command string) bool {
	_, err := exec.LookPath(command)
	return err == nil
}

// AssertAbsent returns an error if any of the named commands are findable via [exec.LookPath].
func AssertAbsent(commands ...string) error {
	for _, command := range commands {
		if HasCommand(command) {
			return fmt.Errorf("expected %s to be absent before bootstrap", command)
		}
	}

	return nil
}

// AssertContains returns an error if output does not contain substr.
func AssertContains(output, substr string) error {
	if strings.Contains(output, substr) {
		return nil
	}

	return fmt.Errorf("expected output to contain %q\n%s", substr, output)
}

// AssertNoStrictWarnings returns an error if output contains sync warning markers.
func AssertNoStrictWarnings(output string) error {
	markers := []string{
		"[WARN]",
		"level=WARN",
		"WARN:",
		"sync step failed",
		"non-critical failures",
		"custom tools completed with failures",
	}
	for _, marker := range markers {
		if strings.Contains(output, marker) {
			return fmt.Errorf("strict smoke output contains warning marker %q\n%s", marker, output)
		}
	}

	return nil
}

// AssertStrictInstallOutput verifies the common strict-smoke output contract.
func AssertStrictInstallOutput(output string) error {
	if err := AssertNoStrictWarnings(output); err != nil {
		return err
	}

	if err := AssertContains(output, "dots debug logging enabled"); err != nil {
		return err
	}

	return nil
}

// AssertCommandsOnPath returns an error if any command is absent from pathEnv.
func AssertCommandsOnPath(pathEnv string, commands ...string) error {
	missing := make([]string, 0)

	for _, command := range commands {
		if HasCommandOnPath(command, pathEnv) {
			continue
		}

		missing = append(missing, command)
	}

	if len(missing) > 0 {
		return fmt.Errorf("expected commands on PATH, missing: %s", strings.Join(missing, ", "))
	}

	return nil
}

// PathWithEntries appends entries to a PATH string while preserving order and uniqueness.
func PathWithEntries(pathEnv string, entries ...string) string {
	seen := make(map[string]struct{})
	parts := make([]string, 0)

	for part := range strings.SplitSeq(pathEnv, ":") {
		if part == "" {
			continue
		}

		if _, ok := seen[part]; ok {
			continue
		}

		seen[part] = struct{}{}
		parts = append(parts, part)
	}

	for _, entry := range entries {
		if entry == "" {
			continue
		}

		if _, ok := seen[entry]; ok {
			continue
		}

		seen[entry] = struct{}{}
		parts = append(parts, entry)
	}

	return strings.Join(parts, ":")
}

// liveStream forwards smoke output to a live stream (stdout or stderr) while
// swallowing that stream's write errors. Go's exec closes the child's output
// pipe read-end if the copy goroutine's Write returns an error, which then kills
// the child (and any subprocess sharing the pipe) with SIGPIPE, surfacing as
// exit status 141. CI log collectors can transiently close the smoke's stdout,
// so swallowing the live stream's errors keeps the pipe drained, leaves the
// captured buffer the assertions read intact, and lets the child run to
// completion.
type liveStream struct {
	stream io.Writer
}

func (s liveStream) Write(payload []byte) (int, error) {
	_, _ = s.stream.Write(payload)
	return len(payload), nil
}

// syncBuffer is a [bytes.Buffer] safe for concurrent writes. os/exec runs one
// copy goroutine per captured stream, so a single [bytes.Buffer] shared by Stdout
// and Stderr is written from two goroutines at once. [bytes.Buffer] is not safe
// for concurrent use, and the race can return a short write; [io.MultiWriter]
// then reports [io.ErrShortWrite], [io.Copy] stops, and os/exec closes the
// child's pipe, killing it with SIGPIPE (exit 141 / "signal: broken pipe").
// Serializing writes removes that race.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(payload []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	// bytes.Buffer.Write never returns a non-nil error, so the discarded error
	// keeps this a clean io.Writer without a spurious wrap.
	written, _ := b.buf.Write(payload)

	return written, nil
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()

	return b.buf.String()
}

func installArgs(installScript string, extraArgs ...string) []string {
	args := []string{installScript, "--use-defaults", "--skip-git"}
	args = append(args, extraArgs...)

	return args
}

// RunInstall runs install.sh --use-defaults --skip-git from repoRoot with the
// given env, streaming output to [os.Stdout]/[os.Stderr] and returning the
// combined output.
func RunInstall(
	ctx context.Context,
	repoRoot string,
	env []string,
	timeout time.Duration,
	extraArgs ...string,
) (string, error) {
	slog.InfoContext(ctx, "running install.sh", "repoRoot", repoRoot)
	callCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	installScript := filepath.Join(repoRoot, "install.sh")
	args := installArgs(installScript, extraArgs...)
	cmd := exec.CommandContext(callCtx, "bash", args...)
	cmd.Env = env
	var output syncBuffer
	cmd.Stdout = io.MultiWriter(liveStream{os.Stdout}, &output)
	cmd.Stderr = io.MultiWriter(liveStream{os.Stderr}, &output)

	err := cmd.Run()
	text := output.String()
	if errors.Is(callCtx.Err(), context.DeadlineExceeded) {
		return text, fmt.Errorf("install timed out")
	}

	if err != nil {
		slog.ErrorContext(ctx, "install failed", "err", err)
		return text, fmt.Errorf("install failed: %w\n%s", err, text)
	}

	return text, nil
}

// GetenvDefault returns the value of environment variable name if non-empty,
// otherwise fallback.
func GetenvDefault(name, fallback string) string {
	if value := os.Getenv(name); value != "" {
		return value
	}

	return fallback
}

// EnvValue returns the value of key in an [os.Environ]-style slice (KEY=VALUE pairs),
// or "" if the key is absent.
func EnvValue(env []string, key string) string {
	prefix := key + "="

	// A command uses the last value when its environment repeats a key.
	for _, entry := range slices.Backward(env) {
		if strings.HasPrefix(entry, prefix) {
			return entry[len(prefix):]
		}
	}

	return ""
}

// HasCommandOnPath reports whether command exists as an executable in any directory
// listed in pathEnv (a colon-separated PATH string).
func HasCommandOnPath(command, pathEnv string) bool {
	for dir := range strings.SplitSeq(pathEnv, ":") {
		if dir == "" {
			continue
		}

		candidate := filepath.Join(dir, command)
		info, err := os.Stat(candidate)
		if err == nil && !info.IsDir() && info.Mode()&0o111 != 0 {
			return true
		}
	}

	return false
}
