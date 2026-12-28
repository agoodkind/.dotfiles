// Command fresh-linux-bootstrap-smoke tests a fresh Linux installation.
package main

import (
	"log/slog"
	"os"

	"goodkind.io/.dotfiles/internal/freshsmoke/linux"
)

func main() {
	slog.Info("fresh-linux-bootstrap-smoke starting")
	os.Exit(linux.Main())
}
