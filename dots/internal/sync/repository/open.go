package repository

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/go-git/go-billy/v5/osfs"
	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/config"
	"github.com/go-git/go-git/v5/plumbing/cache"
	"github.com/go-git/go-git/v5/storage/filesystem"
)

type checkoutStorage struct {
	*filesystem.Storage
}

// OpenCheckout opens the main dotfiles checkout with its local Git settings.
//
// The root argument points to the working tree that contains .git.
//
// Example root:
//
//	"/home/alex/.dotfiles"
func OpenCheckout(root string) (*git.Repository, error) {
	metadata := osfs.New(filepath.Join(root, git.GitDirName))
	storage := filesystem.NewStorage(metadata, cache.NewObjectLRUDefault())

	repo, err := git.Open(&checkoutStorage{Storage: storage}, osfs.New(root))
	if err != nil {
		slog.Warn("opening the dotfiles checkout", "err", err)

		return nil, fmt.Errorf("open dotfiles: %w", err)
	}

	return repo, nil
}

// Config applies worktree settings in memory.
//
// go-git v5 rejects the worktreeConfig extension. The adapter reads
// config.worktree and removes the extension only from the in-memory copy.
//
// Example Git configuration:
//
//	[extensions]
//	    worktreeConfig = true
func (store *checkoutStorage) Config() (*config.Config, error) {
	cfg, err := store.Storage.Config()
	if err != nil {
		return nil, fmt.Errorf("read shared Git settings: %w", err)
	}

	const key = "worktreeConfig"
	extensions := cfg.Raw.Section("extensions")
	enabled := extensions.Option(key)
	extensions.RemoveOption(key)

	if !slices.Contains([]string{"true", "yes", "on", "1"}, strings.ToLower(enabled)) {
		return cfg, nil
	}

	local, err := store.Filesystem().Open("config.worktree")
	if errors.Is(err, os.ErrNotExist) {
		return cfg, nil
	}

	if err != nil {
		slog.Warn("opening worktree settings", "err", err)

		return nil, fmt.Errorf("open worktree settings: %w", err)
	}

	defer local.Close()

	shared, err := cfg.Marshal()
	if err != nil {
		return nil, fmt.Errorf("encode shared Git settings: %w", err)
	}

	merged, err := config.ReadConfig(io.MultiReader(bytes.NewReader(shared), local))
	if err != nil {
		return nil, fmt.Errorf("read worktree settings: %w", err)
	}

	return merged, nil
}
