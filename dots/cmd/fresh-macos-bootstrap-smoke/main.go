// Command fresh-macos-bootstrap-smoke tests a fresh macOS installation.
package main

import (
	"log/slog"
	"os"

	"goodkind.io/.dotfiles/internal/freshsmoke/macos"
)

func main() {
	slog.Info("fresh-macos-bootstrap-smoke starting")
	os.Exit(macos.Main())
}
