// Package main is the entry point for the dots command-line tool.
package main

import (
	"log/slog"
	"os"

	"goodkind.io/.dotfiles/internal/cli"
)

func main() {
	slog.Debug("starting dots")
	os.Exit(cli.Main())
}
