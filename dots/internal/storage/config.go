// Package storage manages config-driven temporary cleanup, build-cache caps,
// and build-root symlink routing across macOS and Linux.
package storage

import (
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"

	"github.com/pelletier/go-toml/v2"
)

const (
	configSubdir        = "dots"
	configFilename      = "storage.toml"
	homeEnvKey          = "HOME"
	xdgCacheHomeEnvKey  = "XDG_CACHE_HOME"
	xdgConfigHomeEnvKey = "XDG_CONFIG_HOME"
)

// Config stores the parsed XDG storage.toml settings.
type Config struct {
	TempCleanup TempCleanupConfig `toml:"temp_cleanup"`
	BuildRoot   BuildRootConfig   `toml:"build_root"`
	CacheCaps   CacheCapsConfig   `toml:"cache_caps"`
	Schedule    ScheduleConfig    `toml:"schedule"`
}

// TempCleanupConfig controls age-based deletion in temporary scratch roots.
type TempCleanupConfig struct {
	MaxAgeDays int      `toml:"max_age_days"`
	Roots      []string `toml:"roots"`
}

// BuildRootConfig controls which volume backs the stable build-root symlink.
type BuildRootConfig struct {
	LinkPath   string           `toml:"link_path"`
	WatchPaths []string         `toml:"watch_paths"`
	Subdirs    []string         `toml:"subdirs"`
	Candidates []BuildCandidate `toml:"candidates"`
}

// BuildCandidate maps one mounted volume check to its cache directory root.
type BuildCandidate struct {
	Volume string `toml:"volume"`
	Root   string `toml:"root"`
}

// CacheCapsConfig enforces maximum byte limits on build cache directories.
type CacheCapsConfig struct {
	Roots []string       `toml:"roots"`
	Rules []CacheCapRule `toml:"rules"`
}

// CacheCapRule defines one capped cache subdirectory under each mounted root.
type CacheCapRule struct {
	Name        string `toml:"name"`
	MaxGB       int64  `toml:"max_gb"`
	Mode        string `toml:"mode"`
	BucketDepth int    `toml:"bucket_depth"`
	// SizeOnly evicts the least recently modified entries by size alone, without
	// protecting recent entries. Eviction can break a running build.
	SizeOnly bool `toml:"size_only"`
}

// ScheduleConfig sets the nightly cleanup time and the cache eviction interval.
type ScheduleConfig struct {
	CleanHour   int `toml:"clean_hour"`
	CleanMinute int `toml:"clean_minute"`
	// EvictIntervalMinutes sets the minutes between eviction runs for size_only
	// rules. Zero disables the eviction job and leaves them to nightly cleanup.
	EvictIntervalMinutes int `toml:"evict_interval_minutes"`
}

// DefaultConfigPath resolves the default XDG path for storage.toml.
//
// When XDG_CONFIG_HOME is set, DefaultConfigPath joins dots/storage.toml
// underneath it. Otherwise it defaults to $HOME/.config/dots/storage.toml.
//
// Example:
//
//	path := storage.DefaultConfigPath()
//	cfg, err := storage.Load(path)
func DefaultConfigPath() string {
	home := os.Getenv(homeEnvKey)
	configHome := resolveXDGDir(xdgConfigHomeEnvKey, home, ".config")

	return filepath.Join(configHome, configSubdir, configFilename)
}

// Load reads and expands storage.toml from configPath.
//
// An empty configPath resolves to DefaultConfigPath. Load expands ${HOME},
// ${XDG_CACHE_HOME}, and ${XDG_CONFIG_HOME} tokens in all configured paths.
//
// Example:
//
//	cfg, err := storage.Load("")
//	if err != nil {
//	    return err
//	}
//	fmt.Println(cfg.BuildRoot.LinkPath)
func Load(configPath string) (Config, error) {
	if configPath == "" {
		configPath = DefaultConfigPath()
	}

	cleanPath := filepath.Clean(configPath)
	root, err := os.OpenRoot(filepath.Dir(cleanPath))
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			slog.Error("storage: Load: opening config dir", "path", cleanPath, "err", err)
		}

		return Config{}, fmt.Errorf("open storage config dir %s: %w", cleanPath, err)
	}

	defer func() { _ = root.Close() }()

	data, err := root.ReadFile(filepath.Base(cleanPath))
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			slog.Error("storage: Load: reading storage config", "path", cleanPath, "err", err)
		}

		return Config{}, fmt.Errorf("read %s: %w", cleanPath, err)
	}

	var cfg Config
	if err := toml.Unmarshal(data, &cfg); err != nil {
		slog.Error("storage: Load: parsing storage config", "path", cleanPath, "err", err)

		return Config{}, fmt.Errorf("parse %s: %w", cleanPath, err)
	}

	expandConfigPaths(&cfg)

	return cfg, nil
}

// TempRoots returns the temporary scratch roots configured in storage.toml.
//
// When the configuration file does not exist or leaves roots empty,
// TempRoots returns fallback unchanged.
//
// Example:
//
//	roots := storage.TempRoots("", []string{"/Volumes/Storage/tmp"})
//	for _, root := range roots {
//	    fmt.Println(root)
//	}
func TempRoots(configPath string, fallback []string) []string {
	cfg, err := Load(configPath)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			slog.Warn("storage: TempRoots: falling back to defaults", "err", err)
		}

		return fallback
	}

	if len(cfg.TempCleanup.Roots) == 0 {
		return fallback
	}

	return cfg.TempCleanup.Roots
}

func expandConfigPaths(cfg *Config) {
	cfg.BuildRoot.LinkPath = expandEnvTokens(cfg.BuildRoot.LinkPath)

	for i, path := range cfg.TempCleanup.Roots {
		cfg.TempCleanup.Roots[i] = expandEnvTokens(path)
	}

	for i, path := range cfg.BuildRoot.WatchPaths {
		cfg.BuildRoot.WatchPaths[i] = expandEnvTokens(path)
	}

	for i, candidate := range cfg.BuildRoot.Candidates {
		cfg.BuildRoot.Candidates[i].Volume = expandEnvTokens(candidate.Volume)
		cfg.BuildRoot.Candidates[i].Root = expandEnvTokens(candidate.Root)
	}

	for i, path := range cfg.CacheCaps.Roots {
		cfg.CacheCaps.Roots[i] = expandEnvTokens(path)
	}
}

func expandEnvTokens(value string) string {
	home := os.Getenv(homeEnvKey)
	cacheHome := resolveXDGDir(xdgCacheHomeEnvKey, home, ".cache")
	configHome := resolveXDGDir(xdgConfigHomeEnvKey, home, ".config")

	replacer := strings.NewReplacer(
		"${HOME}",
		home,
		"$HOME",
		home,
		"${XDG_CACHE_HOME}",
		cacheHome,
		"$XDG_CACHE_HOME",
		cacheHome,
		"${XDG_CONFIG_HOME}",
		configHome,
		"$XDG_CONFIG_HOME",
		configHome,
	)

	return replacer.Replace(value)
}

func resolveXDGDir(envKey string, home string, defaultRel string) string {
	if configured := os.Getenv(envKey); configured != "" {
		return configured
	}

	if home == "" {
		return ""
	}

	return filepath.Join(home, defaultRel)
}
