package storage

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"time"
)

const (
	bytesPerGigabyte  = int64(1024 * 1024 * 1024)
	modeSubdirs       = "subdirs"
	modeFiles         = "files"
	hoursPerDay       = 24
	minBucketDepthOne = 1

	// cacheProtectionWindow keeps recently modified cache entries, even when
	// their total size exceeds the cap, because a build may still use them.
	cacheProtectionWindow = 6 * time.Hour
)

var errUnsupportedCacheMode = errors.New("unsupported cache cap mode")

// CleanReport summarizes what one storage cleanup run removed.
type CleanReport struct {
	TempFilesRemoved   int
	TempDirsRemoved    int
	CacheEntriesTrimed int
	CacheBytesFreed    int64
}

type cacheEntry struct {
	path    string
	modTime time.Time
	size    int64
	isDir   bool
}

// Clean prunes stale temporary files and enforces build-cache size caps.
//
// Clean evaluates each mounted temporary root against max_age_days relative to
// now, then trims the oldest entries in each cache directory exceeding max_gb.
// Clean keeps cache entries modified within cacheProtectionWindow of now, even
// when the cache directory still exceeds max_gb. Rules that set size_only do
// not protect recent entries.
//
// Example:
//
//	report, err := storage.Clean(ctx, cfg, time.Now())
//	if err != nil {
//	    return err
//	}
//	fmt.Printf("removed %d files\n", report.TempFilesRemoved)
func Clean(ctx context.Context, cfg Config, now time.Time) (CleanReport, error) {
	var report CleanReport

	if cfg.TempCleanup.MaxAgeDays > 0 {
		cutoff := now.Add(-time.Duration(cfg.TempCleanup.MaxAgeDays*hoursPerDay) * time.Hour)
		for _, tempRoot := range cfg.TempCleanup.Roots {
			filesRemoved, dirsRemoved := pruneTempRoot(ctx, tempRoot, cutoff)
			report.TempFilesRemoved += filesRemoved
			report.TempDirsRemoved += dirsRemoved
		}
	}

	err := enforceCacheRules(
		ctx,
		cfg.CacheCaps.Roots,
		cfg.CacheCaps.Rules,
		now.Add(-cacheProtectionWindow),
		&report,
	)

	return report, err
}

// Evict enforces the size cap of every cache rule that sets size_only.
//
// Evict deletes the least recently modified entries until each cache directory
// fits within max_gb. It does not change temporary files or other caches.
//
// Example:
//
//	report, err := storage.Evict(ctx, cfg)
//	if err != nil {
//	    return err
//	}
//	fmt.Printf("freed %d bytes\n", report.CacheBytesFreed)
func Evict(ctx context.Context, cfg Config) (CleanReport, error) {
	var report CleanReport
	var rules []CacheCapRule

	for _, rule := range cfg.CacheCaps.Rules {
		if rule.SizeOnly {
			rules = append(rules, rule)
		}
	}

	err := enforceCacheRules(ctx, cfg.CacheCaps.Roots, rules, time.Time{}, &report)

	return report, err
}

func enforceCacheRules(
	ctx context.Context,
	cacheRoots []string,
	rules []CacheCapRule,
	protectedSince time.Time,
	report *CleanReport,
) error {
	for _, cacheRoot := range cacheRoots {
		info, err := os.Stat(cacheRoot)
		if err != nil || !info.IsDir() {
			continue
		}

		for _, rule := range rules {
			trimmed, freed, err := enforceCacheRule(
				ctx,
				filepath.Join(cacheRoot, rule.Name),
				rule,
				protectedSince,
			)
			if err != nil {
				return err
			}

			report.CacheEntriesTrimed += trimmed
			report.CacheBytesFreed += freed
		}
	}

	return nil
}

func pruneTempRoot(ctx context.Context, tempRoot string, cutoff time.Time) (int, int) {
	root, err := os.OpenRoot(filepath.Clean(tempRoot))
	if err != nil {
		return 0, 0
	}

	defer func() { _ = root.Close() }()

	filesRemoved := 0
	var candidateDirs []string

	_ = fs.WalkDir(
		root.FS(),
		".",
		func(relPath string, entry fs.DirEntry, walkErr error) error {
			if walkErr == nil && relPath != "." {
				if entry.IsDir() && hasGitMarker(root, relPath) {
					return fs.SkipDir
				}

				pruneTempEntry(ctx, root, relPath, entry, cutoff, &candidateDirs, &filesRemoved)
			}

			return nil
		},
	)

	dirsRemoved := removeOldEmptyDirs(ctx, root, candidateDirs, cutoff)

	return filesRemoved, dirsRemoved
}

func hasGitMarker(root *os.Root, relPath string) bool {
	_, err := root.Lstat(filepath.Join(relPath, ".git"))

	return err == nil
}

func pruneTempEntry(
	ctx context.Context,
	root *os.Root,
	relPath string,
	entry fs.DirEntry,
	cutoff time.Time,
	candidateDirs *[]string,
	filesRemoved *int,
) {
	if entry.IsDir() {
		*candidateDirs = append(*candidateDirs, relPath)

		return
	}

	fileInfo, statErr := entry.Info()
	if statErr != nil || !fileInfo.ModTime().Before(cutoff) {
		return
	}

	removeErr := root.Remove(relPath)
	if removeErr == nil {
		*filesRemoved++

		return
	}

	slog.WarnContext(
		ctx,
		"storage: pruneTempEntry: removing file",
		"path",
		relPath,
		"err",
		removeErr,
	)
}

func removeOldEmptyDirs(
	ctx context.Context,
	root *os.Root,
	dirs []string,
	cutoff time.Time,
) int {
	removed := 0

	for _, relPath := range slices.Backward(dirs) {
		info, err := root.Lstat(relPath)
		if err != nil || !info.ModTime().Before(cutoff) {
			continue
		}

		if err := root.Remove(relPath); err == nil {
			removed++
		}
	}

	slog.DebugContext(ctx, "storage: removeOldEmptyDirs completed", "removed", removed)

	return removed
}

func enforceCacheRule(
	ctx context.Context,
	cacheDir string,
	rule CacheCapRule,
	protectedSince time.Time,
) (int, int64, error) {
	info, err := os.Stat(cacheDir)
	if errors.Is(err, os.ErrNotExist) {
		return 0, 0, nil
	}

	if err != nil {
		slog.WarnContext(ctx, "storage: enforceCacheRule: stat failed", "dir", cacheDir, "err", err)

		return 0, 0, fmt.Errorf("stat cache dir %s: %w", cacheDir, err)
	}

	if !info.IsDir() {
		return 0, 0, nil
	}

	limitBytes := rule.MaxGB * bytesPerGigabyte
	if limitBytes <= 0 {
		return 0, 0, nil
	}

	entries, err := collectCacheEntries(ctx, cacheDir, rule)
	if err != nil {
		slog.ErrorContext(
			ctx,
			"storage: enforceCacheRule: collecting entries",
			"dir",
			cacheDir,
			"err",
			err,
		)

		return 0, 0, err
	}

	totalBytes := int64(0)

	for _, entry := range entries {
		totalBytes += entry.size
	}

	if totalBytes <= limitBytes {
		return 0, 0, nil
	}

	slices.SortFunc(
		entries,
		func(left, right cacheEntry) int {
			return cmp.Compare(left.modTime.UnixNano(), right.modTime.UnixNano())
		},
	)

	if !rule.SizeOnly {
		firstProtected := slices.IndexFunc(
			entries,
			func(entry cacheEntry) bool {
				return !entry.modTime.Before(protectedSince)
			},
		)
		if firstProtected >= 0 {
			entries = entries[:firstProtected]
		}
	}

	trimmed, freed := trimOldestEntries(ctx, entries, totalBytes, limitBytes)
	if rule.Mode == modeSubdirs && rule.BucketDepth > minBucketDepthOne {
		removeEmptyDirectChildren(ctx, cacheDir)
	}

	return trimmed, freed, nil
}

func collectCacheEntries(
	ctx context.Context,
	cacheDir string,
	rule CacheCapRule,
) ([]cacheEntry, error) {
	switch rule.Mode {
	case modeSubdirs:
		depth := max(rule.BucketDepth, minBucketDepthOne)

		return collectEntriesAtDepth(ctx, cacheDir, depth)
	case modeFiles:
		return collectAllFiles(ctx, cacheDir)
	default:
		slog.ErrorContext(
			ctx,
			"storage: collectCacheEntries: unsupported mode",
			"rule",
			rule.Name,
			"mode",
			rule.Mode,
			"err",
			errUnsupportedCacheMode,
		)

		return nil, fmt.Errorf("%w %q for %s", errUnsupportedCacheMode, rule.Mode, rule.Name)
	}
}

func collectEntriesAtDepth(ctx context.Context, root string, depth int) ([]cacheEntry, error) {
	paths, err := listPathsAtDepth(ctx, root, depth)
	if err != nil {
		return nil, err
	}

	entries := make([]cacheEntry, 0, len(paths))
	for _, path := range paths {
		info, statErr := os.Lstat(path)
		if statErr != nil {
			continue
		}

		size := info.Size()
		modTime := info.ModTime()

		if info.IsDir() {
			size, modTime = measureDir(path, modTime)
		}

		entries = append(
			entries,
			cacheEntry{
				path:    path,
				modTime: modTime,
				size:    size,
				isDir:   info.IsDir(),
			},
		)
	}

	return entries, nil
}

func listPathsAtDepth(ctx context.Context, root string, depth int) ([]string, error) {
	items, err := os.ReadDir(root)
	if err != nil {
		slog.WarnContext(ctx, "storage: listPathsAtDepth: reading dir", "dir", root, "err", err)

		return nil, fmt.Errorf("read cache dir %s: %w", root, err)
	}

	if depth <= minBucketDepthOne {
		paths := make([]string, 0, len(items))
		for _, item := range items {
			paths = append(paths, filepath.Join(root, item.Name()))
		}

		return paths, nil
	}

	var paths []string

	for _, item := range items {
		child := filepath.Join(root, item.Name())
		if !item.IsDir() {
			paths = append(paths, child)

			continue
		}

		nested, nestedErr := listPathsAtDepth(ctx, child, depth-1)
		if nestedErr != nil || len(nested) == 0 {
			paths = append(paths, child)

			continue
		}

		paths = append(paths, nested...)
	}

	return paths, nil
}

func collectAllFiles(ctx context.Context, root string) ([]cacheEntry, error) {
	var entries []cacheEntry

	err := filepath.WalkDir(
		root,
		func(path string, entry fs.DirEntry, walkErr error) error {
			if walkErr == nil && !entry.IsDir() {
				if info, infoErr := entry.Info(); infoErr == nil {
					entries = append(
						entries,
						cacheEntry{
							path:    path,
							modTime: info.ModTime(),
							size:    info.Size(),
							isDir:   false,
						},
					)
				}
			}

			return nil
		},
	)
	if err != nil {
		slog.WarnContext(ctx, "storage: collectAllFiles: walking dir", "dir", root, "err", err)

		return nil, fmt.Errorf("walk cache dir %s: %w", root, err)
	}

	return entries, nil
}

// measureDir returns the total file size under dirPath and the newest
// modification time among dirModTime and everything under dirPath. The
// modification time of dirPath does not change when a nested file changes.
func measureDir(dirPath string, dirModTime time.Time) (int64, time.Time) {
	var total int64

	newest := dirModTime
	_ = filepath.WalkDir(
		dirPath,
		func(_ string, entry fs.DirEntry, walkErr error) error {
			var info fs.FileInfo

			if walkErr == nil {
				info, walkErr = entry.Info()
			}

			if walkErr == nil && !entry.IsDir() {
				total += info.Size()
			}

			if walkErr == nil && info.ModTime().After(newest) {
				newest = info.ModTime()
			}

			return nil
		},
	)

	return total, newest
}

func trimOldestEntries(
	ctx context.Context,
	entries []cacheEntry,
	totalBytes int64,
	limitBytes int64,
) (int, int64) {
	trimmed := 0
	var freed int64

	for _, entry := range entries {
		if totalBytes <= limitBytes {
			break
		}

		if err := removeCacheEntry(ctx, entry); err != nil {
			slog.WarnContext(
				ctx,
				"storage: trimOldestEntries: skipping entry",
				"path",
				entry.path,
				"err",
				err,
			)

			continue
		}

		totalBytes -= entry.size
		freed += entry.size
		trimmed++
	}

	return trimmed, freed
}

func removeCacheEntry(ctx context.Context, entry cacheEntry) error {
	if !entry.isDir {
		if err := os.Remove(entry.path); err != nil {
			slog.ErrorContext(
				ctx,
				"storage: removeCacheEntry: removing file",
				"path",
				entry.path,
				"err",
				err,
			)

			return fmt.Errorf("remove cache file %s: %w", entry.path, err)
		}

		return nil
	}

	if err := os.RemoveAll(entry.path); err != nil {
		if retryErr := os.RemoveAll(entry.path); retryErr != nil {
			slog.ErrorContext(
				ctx,
				"storage: removeCacheEntry: removing dir",
				"path",
				entry.path,
				"err",
				retryErr,
			)

			return fmt.Errorf("remove cache dir %s: %w", entry.path, retryErr)
		}
	}

	return nil
}

func removeEmptyDirectChildren(ctx context.Context, cacheDir string) {
	items, err := os.ReadDir(cacheDir)
	if err != nil {
		slog.DebugContext(
			ctx,
			"storage: removeEmptyDirectChildren: reading dir",
			"dir",
			cacheDir,
			"err",
			err,
		)

		return
	}

	removed := 0

	for _, item := range items {
		if item.IsDir() {
			if err := os.Remove(filepath.Join(cacheDir, item.Name())); err == nil {
				removed++
			}
		}
	}

	slog.DebugContext(
		ctx,
		"storage: removeEmptyDirectChildren completed",
		"dir",
		cacheDir,
		"removed",
		removed,
	)
}
