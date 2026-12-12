package cli

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"

	"goodkind.io/.dotfiles/internal/util"
)

// Zsh uses fcntl locks, which Linux tracks separately from flock locks.
func runLockBusy(args []string) int {
	if len(args) != 1 || (args[0] != "install" && args[0] != "dispatch") {
		fmt.Fprintln(os.Stderr, "Usage: dots lock-busy {install|dispatch}")

		return exitUsage
	}

	dir := util.ResolveConfigPath("${XDG_CACHE_HOME}/dotfiles", "")
	name := "dispatch.flock"
	if args[0] == "install" {
		dir = filepath.Join(os.Getenv(homeEnvKey), ".cache")
		name = "dotfiles_install.flock"
	}

	root, err := os.OpenRoot(filepath.Clean(dir))
	if errors.Is(err, os.ErrNotExist) {
		return exitError
	}

	if err != nil {
		fmt.Fprintln(os.Stderr, "dots: opening lock directory:", err)

		return exitUsage
	}

	defer root.Close()

	file, err := root.Open(name)
	if errors.Is(err, os.ErrNotExist) {
		return exitError
	}

	if err != nil {
		fmt.Fprintln(os.Stderr, "dots: opening lock:", err)

		return exitUsage
	}

	defer file.Close()

	descriptor := file.Fd()
	if descriptor > uintptr(^uint(0)>>1) {
		fmt.Fprintln(os.Stderr, "dots: lock file descriptor exceeds int bounds")

		return exitUsage
	}

	err = syscall.Flock(int(descriptor), syscall.LOCK_SH|syscall.LOCK_NB)
	if errors.Is(err, syscall.EWOULDBLOCK) {
		return exitOK
	}

	if err != nil {
		fmt.Fprintln(os.Stderr, "dots: checking lock:", err)

		return exitUsage
	}

	return exitError
}
