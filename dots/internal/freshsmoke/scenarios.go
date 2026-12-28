package freshsmoke

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

var (
	releaseVersion = regexp.MustCompile("^dots [0-9]{12}-[0-9a-f]+-[0-9a-f]+$")
	errGoOnPath    = errors.New("remove Go from the smoke test PATH before installing dots")
	errCachedDots  = errors.New("the smoke test requires an empty dots cache")
	errReplaced    = errors.New("the second install replaced or modified the cached dots release")
	errVersion     = errors.New("expected a dots release version")
)

// RunReleaseInstalls tests two installs on a host without Go.
//
// The first install downloads dots. The second must reuse the executable.
//
// Example output from dots version:
//
//	dots 202612280056-1-35a891d
func RunReleaseInstalls(
	ctx context.Context,
	repoRoot string,
	env []string,
	expectedPath string,
	timeout time.Duration,
) error {
	if HasCommandOnPath("go", EnvValue(env, "PATH")) {
		return errGoOnPath
	}

	binary := filepath.Join(EnvValue(env, "DOTS_BINARY_DIR"), "dots")
	_, err := os.Stat(binary)
	if err == nil {
		return fmt.Errorf("%w: %q", errCachedDots, binary)
	}

	if !errors.Is(err, os.ErrNotExist) {
		slog.ErrorContext(ctx, "checking the dots cache", "err", err)

		return fmt.Errorf("checking the dots cache: %w", err)
	}

	first, err := installRelease(ctx, repoRoot, env, timeout, binary)
	if err != nil {
		return fmt.Errorf("first install: %w", err)
	}

	err = AssertCommandsOnPath(expectedPath, "rg", "zsh")
	if err != nil {
		return fmt.Errorf("first install commands: %w", err)
	}

	second, err := installRelease(ctx, repoRoot, env, timeout, binary)
	if err != nil {
		return fmt.Errorf("second install: %w", err)
	}

	if !os.SameFile(first, second) || !first.ModTime().Equal(second.ModTime()) {
		return errReplaced
	}

	return nil
}

func installRelease(
	ctx context.Context,
	repoRoot string,
	env []string,
	timeout time.Duration,
	binary string,
) (os.FileInfo, error) {
	output, err := RunInstall(ctx, repoRoot, env, timeout, "--strict")
	if err != nil {
		return nil, err
	}

	err = AssertStrictInstallOutput(output)
	if err != nil {
		return nil, err
	}

	command := exec.CommandContext(ctx, binary, "version")
	command.Env = env
	version, err := command.Output()
	if err != nil {
		slog.ErrorContext(ctx, "reading the installed dots version", "err", err)

		return nil, fmt.Errorf("running dots version: %w", err)
	}

	tag := strings.TrimSpace(string(version))
	if !releaseVersion.MatchString(tag) {
		return nil, fmt.Errorf("%w, got %q", errVersion, tag)
	}

	slog.InfoContext(ctx, "verified the installed dots version", "version", tag)

	info, err := os.Stat(binary)
	if err != nil {
		slog.ErrorContext(ctx, "checking the installed dots executable", "err", err)

		return nil, fmt.Errorf("checking the installed dots executable: %w", err)
	}

	return info, nil
}
