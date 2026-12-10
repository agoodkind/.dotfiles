// Package main is the entry point for the dots command-line tool.
package main

import (
	"log/slog"
	"os"

	"goodkind.io/.dotfiles/internal/cli"
	"goodkind.io/.dotfiles/internal/telemetry"
)

func main() {
	telemetry.ConfigureDefaultSlogFromEnv()
	slog.Debug("dots debug logging enabled")
	os.Exit(cli.Main())
}
