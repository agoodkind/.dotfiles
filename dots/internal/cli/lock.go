package cli

import (
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"syscall"

	"github.com/spf13/cobra"

	"goodkind.io/.dotfiles/internal/util"
)

var (
	errLockFree       = errors.New("lock is free")
	errLockDescriptor = errors.New("lock file descriptor exceeds int bounds")
)

func newLockCmd() *cobra.Command {
	return &cobra.Command{
		Use:       "lock-busy {install|dispatch}",
		Short:     "Check whether installation or dispatch is active",
		ValidArgs: []string{"install", "dispatch"},
		Args:      cobra.MatchAll(cobra.ExactArgs(1), cobra.OnlyValidArgs),
		RunE:      runLockBusy,
	}
}

// Zsh uses fcntl locks, which Linux tracks separately from flock locks.
func runLockBusy(cmd *cobra.Command, args []string) error {
	dir := util.ResolveConfigPath("${XDG_CACHE_HOME}/dotfiles", "")
	name := "dispatch.flock"
	if args[0] == "install" {
		dir = filepath.Join(os.Getenv(homeEnvKey), ".cache")
		name = "dotfiles_install.flock"
	}

	root, err := os.OpenRoot(filepath.Clean(dir))
	if errors.Is(err, os.ErrNotExist) {
		return errLockFree
	}

	if err != nil {
		slog.ErrorContext(cmd.Context(), "opening lock directory", "err", err)

		return fmt.Errorf("opening lock directory: %w", err)
	}

	defer root.Close()

	file, err := root.Open(name)
	if errors.Is(err, os.ErrNotExist) {
		return errLockFree
	}

	if err != nil {
		slog.ErrorContext(cmd.Context(), "opening lock", "err", err)

		return fmt.Errorf("opening lock: %w", err)
	}

	defer file.Close()

	descriptor := file.Fd()
	if descriptor > uintptr(^uint(0)>>1) {
		return errLockDescriptor
	}

	err = syscall.Flock(int(descriptor), syscall.LOCK_SH|syscall.LOCK_NB)
	if errors.Is(err, syscall.EWOULDBLOCK) {
		return nil
	}

	if err != nil {
		slog.ErrorContext(cmd.Context(), "checking lock", "err", err)

		return fmt.Errorf("checking lock: %w", err)
	}

	return errLockFree
}
