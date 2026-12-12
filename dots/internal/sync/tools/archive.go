package tools

import (
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
)

func installManPages(dir string) error {
	home, err := os.UserHomeDir()
	if err != nil {
		slog.Warn("resolving manual directory", "err", err)

		return fmt.Errorf("resolving home directory: %w", err)
	}

	source := filepath.Join(dir, "man", "man1")
	entries, err := os.ReadDir(source)
	if err != nil {
		return fmt.Errorf("reading archive manuals: %w", err)
	}

	target := filepath.Join(home, ".local", "share", "man", "man1")
	if err := os.MkdirAll(target, 0o755); err != nil {
		return fmt.Errorf("creating manual directory: %w", err)
	}

	installed := false

	for _, entry := range entries {
		if !entry.Type().IsRegular() || !strings.HasSuffix(entry.Name(), ".1") {
			continue
		}

		page := filepath.Join(source, entry.Name())
		if err := copyToolFile(page, filepath.Join(target, entry.Name()), 0o644); err != nil {
			return err
		}

		installed = true
	}

	if !installed {
		return errMissingManuals
	}

	return nil
}

func copyToolFile(src, dst string, mode os.FileMode) error {
	input, err := os.Open(filepath.Clean(src))
	if err != nil {
		slog.Warn("opening archive file", "err", err)

		return fmt.Errorf("opening archive file %s: %w", src, err)
	}
	defer input.Close()

	return writeToolFile(input, dst, mode)
}

func writeToolFile(src io.Reader, dst string, mode os.FileMode) error {
	output, err := os.CreateTemp(filepath.Dir(dst), ".dots-tool-*")
	if err != nil {
		slog.Warn("staging tool file", "err", err)

		return fmt.Errorf("staging %s: %w", dst, err)
	}
	defer os.Remove(output.Name())

	const maxSize = 512 * 1024 * 1024
	size, writeErr := io.Copy(output, io.LimitReader(src, maxSize+1))
	if err := errors.Join(writeErr, output.Close()); err != nil {
		return fmt.Errorf("writing %s: %w", dst, err)
	}

	if size > maxSize {
		return fmt.Errorf("%w: %s", errToolFileTooLarge, dst)
	}

	if err := os.Chmod(output.Name(), mode); err != nil {
		return fmt.Errorf("setting permissions on %s: %w", dst, err)
	}

	if err := os.Rename(output.Name(), filepath.Clean(dst)); err != nil {
		return fmt.Errorf("installing %s: %w", dst, err)
	}

	return nil
}
