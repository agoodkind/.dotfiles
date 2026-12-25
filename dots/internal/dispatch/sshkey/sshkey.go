// Package sshkey implements SSH key loading for the dispatch worker.
package sshkey

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"goodkind.io/.dotfiles/internal/cmdexec"
	"goodkind.io/.dotfiles/internal/telemetry"
)

const (
	agentSocketEnvKey = "SSH_AUTH_SOCK"
	sshAddPath        = "/usr/bin/ssh-add"
)

// Load loads the ed25519 SSH key into the macOS keychain if it is not already present.
func Load(ctx context.Context, dispatchLogger *telemetry.Logger) error {
	if runtime.GOOS != "darwin" {
		return nil
	}

	return load(
		ctx,
		dispatchLogger,
		func(args ...string) (string, error) {
			return cmdexec.OutputWithLogger(ctx, dispatchLogger, sshAddPath, args...)
		},
	)
}

func load(
	ctx context.Context,
	dispatchLogger *telemetry.Logger,
	runSSHAdd func(args ...string) (string, error),
) error {
	// Shells started with a minimal environment do not have an SSH agent.
	if os.Getenv(agentSocketEnvKey) == "" {
		dispatchLogger.InfoContext(ctx, "skipping ssh key load: "+agentSocketEnvKey+" is not set")
		return nil
	}

	output, err := runSSHAdd("-l")
	if err == nil && strings.Contains(output, "id_ed25519") {
		dispatchLogger.InfoContext(ctx, "ssh key already loaded")
		return nil
	}

	output, err = runSSHAdd(
		"--apple-use-keychain",
		filepath.Join(os.Getenv("HOME"), ".ssh", "id_ed25519"),
	)
	if err != nil {
		slog.WarnContext(ctx, "sshkey: Load: ssh-add failed", "err", err)
		return fmt.Errorf("running ssh-add: %w: %s", err, strings.TrimSpace(output))
	}

	dispatchLogger.InfoContext(ctx, "loaded id_ed25519 into keychain")

	return nil
}
