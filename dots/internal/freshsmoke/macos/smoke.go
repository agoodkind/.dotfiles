// Package macos tests dotfiles installation on macOS without Go.
package macos

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"goodkind.io/.dotfiles/internal/freshsmoke"
)

const (
	defaultTartImage = "ghcr.io/cirruslabs/macos-tahoe-base:latest"
	defaultTimeout   = 45 * time.Minute
	cleanupTimeout   = 30 * time.Second
)

type options struct {
	repoRoot        string
	tart            bool
	image           string
	inVM            bool
	githubTokenFile string
}

// Main runs the macOS bootstrap smoke test.
//
// It returns zero on success and one on failure.
//
// Example output:
//
//	fresh-macos-bootstrap: passed
func Main() int {
	if err := run(); err != nil {
		fmt.Fprintf(os.Stderr, "fresh-macos-bootstrap: %v\n", err)

		return 1
	}

	return 0
}

func run() error {
	ctx, cancel := context.WithTimeout(context.Background(), defaultTimeout)
	defer cancel()
	opts := parseOptions()
	switch {
	case opts.inVM:
		return runInsideVM(ctx, opts.repoRoot, opts.githubTokenFile)
	case opts.tart:
		return runWithTart(ctx, opts)
	default:
		return runDirect(ctx, opts.repoRoot, githubTokenFromEnv())
	}
}

func parseOptions() options {
	var opts options
	flag.StringVar(&opts.repoRoot, "repo-root", "", "repository root")
	flag.BoolVar(&opts.tart, "tart", false, "run inside a Tart macOS VM (requires tart CLI)")
	flag.StringVar(
		&opts.image,
		"image",
		freshsmoke.GetenvDefault("DOTFILES_FRESH_MACOS_IMAGE", defaultTartImage),
		"Tart OCI image to clone",
	)
	flag.BoolVar(&opts.inVM, "in-vm", false, "run assertions inside the Tart VM (internal use)")
	flag.StringVar(
		&opts.githubTokenFile,
		"github-token-file",
		"",
		"file containing a GitHub token for VM release downloads",
	)
	flag.Parse()

	return opts
}

// runDirect tests installation with only macOS system tools on PATH.
func runDirect(ctx context.Context, repoRoot, token string) error {
	slog.InfoContext(ctx, "running direct mode")
	repoRoot, err := resolveRepoRoot(repoRoot)
	if err != nil {
		return err
	}

	home, err := os.MkdirTemp("", "dotfiles-fresh-macos-*")
	if err != nil {
		slog.ErrorContext(ctx, "creating smoke home", "err", err)

		return fmt.Errorf("creating smoke home: %w", err)
	}
	defer os.RemoveAll(home)

	dotsBinaryDir := filepath.Join(home, ".cache", "dots", "bin")
	env := append(
		os.Environ(),
		"HOME="+home,
		"DOTDOTFILES="+repoRoot,
		"DOTFILES_LOG_LEVEL=debug",
		"XDG_CACHE_HOME="+filepath.Join(home, ".cache"),
		"DOTS_BINARY=",
		"DOTS_BINARY_DIR="+dotsBinaryDir,
		"PATH=/usr/bin:/bin:/usr/sbin:/sbin",
	)
	env = appendGitHubTokenEnv(env, token)

	expectedPath := macSmokePath(home, freshsmoke.EnvValue(env, "PATH"))
	err = freshsmoke.RunReleaseInstalls(ctx, repoRoot, env, expectedPath, defaultTimeout)
	if err != nil {
		return fmt.Errorf("testing the macOS release: %w", err)
	}

	fmt.Fprintln(os.Stdout, "fresh-macos-bootstrap: passed")

	return nil
}

func macSmokePath(home string, basePath string) string {
	return freshsmoke.PathWithEntries(
		basePath,
		"/opt/homebrew/bin",
		"/usr/local/bin",
		filepath.Join(home, ".local", "bin"),
		filepath.Join(home, ".cargo", "bin"),
	)
}

// runWithTart shares the checkout and smoke executable with a macOS VM.
// The Tart Guest Agent runs the test inside the VM.
func runWithTart(ctx context.Context, opts options) error {
	repoRoot, err := resolveRepoRoot(opts.repoRoot)
	if err != nil {
		return err
	}

	if _, err := exec.LookPath("tart"); err != nil {
		slog.ErrorContext(ctx, "locating Tart", "err", err)

		return fmt.Errorf("run brew install openai/tools/tart: %w", err)
	}

	vmName := "dotfiles-smoke-" + strconv.FormatInt(time.Now().Unix(), 10)
	slog.InfoContext(ctx, "cloning the Tart image", "image", opts.image, "vm", vmName)
	if err := streamCommand(ctx, "tart", "clone", opts.image, vmName); err != nil {
		return fmt.Errorf("cloning Tart image: %w", err)
	}

	defer func() {
		slog.InfoContext(ctx, "deleting the Tart VM", "vm", vmName)
		cleanupCtx, cleanupCancel := context.WithTimeout(context.WithoutCancel(ctx), cleanupTimeout)
		defer cleanupCancel()
		_ = streamCommand(cleanupCtx, "tart", "delete", vmName)
	}()

	selfPath, err := os.Executable()
	if err != nil {
		slog.ErrorContext(ctx, "resolving smoke binary path", "err", err)

		return fmt.Errorf("resolving smoke binary path: %w", err)
	}

	tokenDir := ""
	tokenPathInVM := ""
	if token := githubTokenFromEnv(); token != "" {
		tokenDir, err = os.MkdirTemp("", "dotfiles-smoke-secrets-*")
		if err != nil {
			slog.ErrorContext(ctx, "creating smoke secrets dir", "err", err)

			return fmt.Errorf("creating smoke secrets dir: %w", err)
		}
		defer os.RemoveAll(tokenDir)
		tokenPath := filepath.Join(tokenDir, "gh")
		if err := os.WriteFile(tokenPath, []byte(token), 0o600); err != nil {
			slog.ErrorContext(ctx, "writing GitHub token file", "err", err)

			return fmt.Errorf("writing GitHub token file: %w", err)
		}

		tokenPathInVM = filepath.Join("/Volumes/My Shared Files", "smoke-auth", "gh")
	}

	// Start the VM in the background; tart run blocks until the VM shuts down.
	// context.WithoutCancel creates a context that inherits values from ctx but
	// cannot be canceled, so the VM process outlives the SSH session context.
	vmCtx := context.WithoutCancel(ctx)
	runArgs := []string{
		"run",
		vmName,
		"--no-graphics",
		"--dir=workspace:" + repoRoot + ":ro",
		"--dir=smoke:" + filepath.Dir(selfPath) + ":ro",
	}
	if tokenDir != "" {
		runArgs = append(runArgs, "--dir=smoke-auth:"+tokenDir+":ro")
	}

	vmCmd := exec.CommandContext(vmCtx, "tart", runArgs...)
	vmCmd.Stdout = os.Stdout
	vmCmd.Stderr = os.Stderr
	if err := vmCmd.Start(); err != nil {
		slog.ErrorContext(ctx, "starting Tart VM", "vm", vmName, "err", err)

		return fmt.Errorf("starting Tart VM: %w", err)
	}

	defer func() { _ = vmCmd.Process.Kill() }()

	slog.InfoContext(ctx, "waiting for the Tart Guest Agent", "vm", vmName)
	if err := waitForTartExec(ctx, vmName); err != nil {
		return err
	}

	slog.InfoContext(ctx, "running the smoke test in the Tart VM", "vm", vmName)

	smokePath := "/Volumes/My Shared Files/smoke/" + filepath.Base(selfPath)
	repoInVM := "/Volumes/My Shared Files/workspace"
	execArgs := []string{"exec", vmName, smokePath, "--in-vm", "--repo-root", repoInVM}
	if tokenPathInVM != "" {
		execArgs = append(execArgs, "--github-token-file", tokenPathInVM)
	}

	if err := streamCommand(ctx, "tart", execArgs...); err != nil {
		return fmt.Errorf("smoke inside Tart VM: %w", err)
	}

	return nil
}

// runInsideVM runs assertions from inside a Tart VM where the dotfiles repo
// is mounted read-only (typically at /Volumes/My Shared Files/workspace).
const vmSmokeRepoDir = "/tmp/dotfiles-smoke-repo"

// cloneWorkspaceInVM copies the read-only VM workspace mount to a writable
// path, scrubs stale in-flight git state from the developer's machine, and
// points origin at the read-only mount. A git fetch then reads the mount
// without network access and without writing to the Tart shared-files mount.
func cloneWorkspaceInVM(ctx context.Context, roMount string) error {
	slog.InfoContext(
		ctx,
		"copying workspace to writable path",
		"src",
		roMount,
		"dest",
		vmSmokeRepoDir,
	)
	// rsync --safe-links skips symlinks that point outside the source tree,
	// which handles .claude/ entries that symlink to absolute host paths.
	// filepath.Clean normalises roMount so gosec G204 is satisfied.
	rsSrc := filepath.Clean(roMount) + "/"
	cmd := exec.CommandContext(ctx, "rsync", "-a", "--safe-links", rsSrc, vmSmokeRepoDir)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		slog.ErrorContext(ctx, "copying workspace", "err", err)

		return fmt.Errorf("copying workspace: %w", err)
	}

	for _, name := range []string{"MERGE_HEAD", "MERGE_MSG", "CHERRY_PICK_HEAD", "REVERT_HEAD"} {
		_ = os.Remove(filepath.Join(vmSmokeRepoDir, ".git", name))
	}

	if err := streamCommand(
		ctx,
		"git",
		"-C",
		vmSmokeRepoDir,
		"remote",
		"set-url",
		"origin",
		roMount,
	); err != nil {
		return err
	}

	return nil
}

func runInsideVM(ctx context.Context, repoRoot string, githubTokenFile string) error {
	if repoRoot == "" {
		repoRoot = "/Volumes/My Shared Files/workspace"
	}

	if err := freshsmoke.AssertAbsent("rg", "go", "shfmt", "ast-grep"); err != nil {
		slog.ErrorContext(ctx, "asserting absent tools", "err", err)

		return fmt.Errorf("asserting absent tools: %w", err)
	}

	if err := cloneWorkspaceInVM(ctx, repoRoot); err != nil {
		return err
	}

	token, err := readGitHubTokenFile(githubTokenFile)
	if err != nil {
		slog.ErrorContext(ctx, "reading GitHub token file", "err", err)

		return fmt.Errorf("reading GitHub token file: %w", err)
	}

	return runDirect(ctx, vmSmokeRepoDir, token)
}

func githubTokenFromEnv() string {
	token := strings.TrimSpace(os.Getenv("GITHUB_TOKEN"))
	if token != "" {
		return token
	}

	return strings.TrimSpace(os.Getenv("GH_TOKEN"))
}

func readGitHubTokenFile(path string) (string, error) {
	if path == "" {
		return "", nil
	}

	contents, err := os.ReadFile(filepath.Clean(path))
	if err != nil {
		slog.Warn("reading GitHub token file", "err", err)

		return "", fmt.Errorf("reading GitHub token file %s: %w", path, err)
	}

	return strings.TrimSpace(string(contents)), nil
}

func appendGitHubTokenEnv(env []string, token string) []string {
	if token == "" {
		return env
	}

	return append(env, "GITHUB_TOKEN="+token)
}

// waitForTartExec checks whether the Tart Guest Agent can run commands.
// A new VM can report an IP address before the agent starts.
func waitForTartExec(ctx context.Context, vmName string) error {
	const pollInterval = 5 * time.Second
	const maxWait = 5 * time.Minute
	deadline := time.Now().Add(maxWait)

	for {
		cmd := exec.CommandContext(ctx, "tart", "exec", vmName, "true")
		if err := cmd.Run(); err == nil {
			return nil
		}

		if time.Now().After(deadline) {
			err := fmt.Errorf(
				"waiting %v for the Tart Guest Agent in %s: %w",
				maxWait,
				vmName,
				context.DeadlineExceeded,
			)
			slog.ErrorContext(ctx, "tart Guest Agent timeout", "vm", vmName, "err", err)

			return err
		}

		select {
		case <-ctx.Done():
			err := fmt.Errorf("context canceled waiting for tart Guest Agent: %w", ctx.Err())
			slog.ErrorContext(
				ctx,
				"context canceled waiting for tart Guest Agent",
				"vm",
				vmName,
				"err",
				err,
			)

			return err
		case <-time.After(pollInterval):
		}
	}
}

func streamCommand(ctx context.Context, command string, args ...string) error {
	slog.InfoContext(ctx, "running command", "command", command)
	cmd := exec.CommandContext(ctx, command, args...)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		slog.ErrorContext(ctx, "running command", "command", command, "err", err)

		return fmt.Errorf("running %s: %w", command, err)
	}

	return nil
}

func resolveRepoRoot(repoRoot string) (string, error) {
	if repoRoot == "" {
		workingDirectory, err := os.Getwd()
		if err != nil {
			slog.Error("resolving current directory", "err", err)

			return "", fmt.Errorf("resolving current directory: %w", err)
		}

		repoRoot = filepath.Dir(filepath.Dir(workingDirectory))
	}

	absolute, err := filepath.Abs(repoRoot)
	if err != nil {
		slog.Error("resolving repo root", "path", repoRoot, "err", err)

		return "", fmt.Errorf("resolving repo root %s: %w", repoRoot, err)
	}

	return absolute, nil
}
