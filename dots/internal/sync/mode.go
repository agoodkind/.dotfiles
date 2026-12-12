package sync

import (
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"

	"goodkind.io/.dotfiles/internal/catalog"
	"goodkind.io/.dotfiles/internal/clock"
	"goodkind.io/.dotfiles/internal/util"
)

// Mode selects the work for a sync regardless of who requested it.
type Mode uint8

const (
	// Standard applies configuration and installs missing dependencies.
	Standard Mode = iota
	// Quick applies configuration without provisioning packages.
	Quick
	// Extensive also updates dependencies and runs maintenance.
	Extensive
)

var (
	errConflictingModes = errors.New("choose either --quick or --extensive")
	errMissingMarker    = errors.New("set weekly_update_marker in the dispatch configuration")
)

// SelectMode rejects conflicting sync flags.
//
// With neither flag, sync installs missing dependencies.
//
// Example:
//
//	mode, err := sync.SelectMode(quick, extensive)
//	if err != nil {
//		return err
//	}
//	options.Mode = mode
func SelectMode(quick, extensive bool) (Mode, error) {
	switch {
	case quick && extensive:
		return Standard, errConflictingModes
	case quick:
		return Quick, nil
	case extensive:
		return Extensive, nil
	default:
		return Standard, nil
	}
}

func weeklyMarker(dotfiles string) string {
	return util.ResolveConfigPath(catalog.DefaultDispatchConfig().WeeklyUpdateMarker, dotfiles)
}

func recordCompletion(path string) error {
	if path == "" {
		return errMissingMarker
	}

	if err := util.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("creating marker directory: %w", err)
	}

	file, err := os.CreateTemp(filepath.Dir(path), ".weekly-update-*")
	if err != nil {
		slog.Error("creating weekly marker", "err", err)

		return fmt.Errorf("creating weekly marker: %w", err)
	}
	defer os.Remove(file.Name())

	_, writeErr := file.WriteString(strconv.FormatInt(clock.Now().Unix(), 10))
	if err := errors.Join(writeErr, file.Close()); err != nil {
		slog.Error("writing weekly marker", "err", err)

		return fmt.Errorf("writing weekly marker: %w", err)
	}

	if err := os.Rename(file.Name(), filepath.Clean(path)); err != nil {
		slog.Error("recording extensive sync completion", "err", err)

		return fmt.Errorf("recording extensive sync completion: %w", err)
	}

	return nil
}
