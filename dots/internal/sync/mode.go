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

func weeklyMarker(dotfiles string) (string, error) {
	cfg, err := catalog.DefaultDispatchConfig()
	if err != nil {
		slog.Error("loading dispatch configuration", "err", err)

		return "", fmt.Errorf("loading dispatch configuration: %w", err)
	}

	return util.ResolveConfigPath(cfg.WeeklyUpdateMarker, dotfiles), nil
}

func revisionMarker() string {
	return util.ResolveConfigPath("${XDG_CACHE_HOME}/dotfiles/applied_revision", "")
}

// NeedsSync checks whether the checkout requires a sync.
//
// A missing record triggers a sync on the first login.
//
// Example:
//
//	pending, err := NeedsSync(revision)
//	if err != nil {
//		return err
//	}
func NeedsSync(revision string) (bool, error) {
	data, err := os.ReadFile(filepath.Clean(revisionMarker()))
	if errors.Is(err, os.ErrNotExist) {
		return true, nil
	}

	if err != nil {
		slog.Error("reading applied revision", "err", err)

		return false, fmt.Errorf("reading applied revision: %w", err)
	}

	return string(data) != revision, nil
}

func recordCompletion(options Options, dotfiles, revision string) error {
	if options.DryRun || options.SkipNetwork {
		return nil
	}

	if revision != "" && !options.SkipCorpusSync {
		if err := writeMarker(revisionMarker(), revision); err != nil {
			return err
		}
	}

	if options.Mode == Extensive {
		marker, err := weeklyMarker(dotfiles)
		if err != nil {
			return err
		}

		return writeMarker(marker, strconv.FormatInt(clock.Now().Unix(), 10))
	}

	return nil
}

func writeMarker(path, value string) error {
	if path == "" {
		return errMissingMarker
	}

	if err := util.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("creating marker directory: %w", err)
	}

	file, err := os.CreateTemp(filepath.Dir(path), ".sync-marker-*")
	if err != nil {
		slog.Error("creating sync marker", "err", err)

		return fmt.Errorf("creating sync marker: %w", err)
	}
	defer os.Remove(file.Name())

	_, writeErr := file.WriteString(value)
	if err := errors.Join(writeErr, file.Close()); err != nil {
		slog.Error("writing sync marker", "err", err)

		return fmt.Errorf("writing sync marker: %w", err)
	}

	if err := os.Rename(file.Name(), filepath.Clean(path)); err != nil {
		slog.Error("recording sync completion", "err", err)

		return fmt.Errorf("recording sync completion: %w", err)
	}

	return nil
}
