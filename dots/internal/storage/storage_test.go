package storage

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestLoadExpandsXDGPaths(t *testing.T) {
	root := t.TempDir()
	cacheHome := filepath.Join(root, "xdg-cache")
	t.Setenv("XDG_CACHE_HOME", cacheHome)

	configDir := filepath.Join(root, "config")
	if err := os.MkdirAll(configDir, 0o755); err != nil {
		t.Fatal(err)
	}

	tomlData := `
[temp_cleanup]
max_age_days = 1
roots = ["${XDG_CACHE_HOME}/tmp"]

[build_root]
link_path = "${XDG_CACHE_HOME}/build-root"
watch_paths = ["/Volumes"]
subdirs = ["cargo"]
candidates = [
    { volume = "/Volumes/ExternalStorage", root = "/Volumes/ExternalStorage/Caches" },
]
`
	cfgPath := filepath.Join(configDir, "storage.toml")
	if err := os.WriteFile(cfgPath, []byte(tomlData), 0o644); err != nil {
		t.Fatal(err)
	}

	cfg, err := Load(cfgPath)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}

	wantLink := filepath.Join(cacheHome, "build-root")
	if cfg.BuildRoot.LinkPath != wantLink {
		t.Fatalf("LinkPath = %q, want %q", cfg.BuildRoot.LinkPath, wantLink)
	}

	wantTemp := filepath.Join(cacheHome, "tmp")
	if len(cfg.TempCleanup.Roots) != 1 || cfg.TempCleanup.Roots[0] != wantTemp {
		t.Fatalf("TempCleanup.Roots = %v, want [%q]", cfg.TempCleanup.Roots, wantTemp)
	}
}

func TestSyncLinksSelectsPrimaryAndFallsBack(t *testing.T) {
	root := t.TempDir()
	externalVol := filepath.Join(root, "external")
	storageVol := filepath.Join(root, "storage")
	linkPath := filepath.Join(root, "cache", "build-root")

	if err := os.MkdirAll(storageVol, 0o755); err != nil {
		t.Fatal(err)
	}

	cfg := Config{
		BuildRoot: BuildRootConfig{
			LinkPath: linkPath,
			Subdirs:  []string{"cargo", "go-build"},
			Candidates: []BuildCandidate{
				{Volume: externalVol, Root: filepath.Join(externalVol, "Caches")},
				{Volume: storageVol, Root: storageVol},
			},
		},
	}

	target, err := SyncLinks(context.Background(), cfg)
	if err != nil {
		t.Fatalf("SyncLinks() fallback error = %v", err)
	}

	if target != storageVol {
		t.Fatalf("fallback target = %q, want %q", target, storageVol)
	}

	if err := os.MkdirAll(externalVol, 0o755); err != nil {
		t.Fatal(err)
	}

	target, err = SyncLinks(context.Background(), cfg)
	if err != nil {
		t.Fatalf("SyncLinks() primary error = %v", err)
	}

	wantPrimary := filepath.Join(externalVol, "Caches")
	if target != wantPrimary {
		t.Fatalf("primary target = %q, want %q", target, wantPrimary)
	}

	gotLink, err := os.Readlink(linkPath)
	if err != nil || gotLink != wantPrimary {
		t.Fatalf("symlink target = %q (err=%v), want %q", gotLink, err, wantPrimary)
	}
}

func TestCleanPrunesOldTempAndEnforcesCacheCaps(t *testing.T) {
	root := t.TempDir()
	now := time.Date(2026, 12, 20, 16, 0, 0, 0, time.UTC)
	oldTime := now.Add(-48 * time.Hour)
	newTime := now.Add(-1 * time.Hour)

	tempRoot := filepath.Join(root, "tmp")
	if err := os.MkdirAll(tempRoot, 0o755); err != nil {
		t.Fatal(err)
	}

	oldFile := filepath.Join(tempRoot, "stale.txt")
	newFile := filepath.Join(tempRoot, "fresh.txt")
	worktreeFile := filepath.Join(tempRoot, "wt-repo", "tracked.txt")
	worktreeGit := filepath.Join(tempRoot, "wt-repo", ".git")
	writeSizedFile(t, oldFile, 16, oldTime)
	writeSizedFile(t, newFile, 16, newTime)
	writeSizedFile(t, worktreeFile, 16, oldTime)
	writeSizedFile(t, worktreeGit, 16, oldTime)

	cacheRoot := filepath.Join(root, "caches")
	oldBucket := filepath.Join(cacheRoot, "cargo", "aa", "oldhash")
	newBucket := filepath.Join(cacheRoot, "cargo", "bb", "newhash")
	writeSizedFile(t, filepath.Join(oldBucket, "blob.bin"), 64, oldTime)
	writeSizedFile(t, filepath.Join(newBucket, "blob.bin"), 64, newTime)
	_ = os.Chtimes(oldBucket, oldTime, oldTime)
	_ = os.Chtimes(newBucket, newTime, newTime)

	cfg := Config{
		TempCleanup: TempCleanupConfig{
			MaxAgeDays: 1,
			Roots:      []string{tempRoot},
		},
		CacheCaps: CacheCapsConfig{
			Roots: []string{cacheRoot},
			Rules: []CacheCapRule{
				{Name: "cargo", MaxGB: 1, Mode: modeSubdirs, BucketDepth: 2},
			},
		},
	}

	report, err := Clean(context.Background(), cfg, now)
	if err != nil {
		t.Fatalf("Clean() error = %v", err)
	}

	if report.TempFilesRemoved != 1 {
		t.Fatalf("TempFilesRemoved = %d, want 1", report.TempFilesRemoved)
	}

	if _, err := os.Stat(oldFile); !os.IsNotExist(err) {
		t.Fatalf("expected %s to be deleted", oldFile)
	}

	if _, err := os.Stat(newFile); err != nil {
		t.Fatalf("expected %s to remain: %v", newFile, err)
	}

	if _, err := os.Stat(worktreeFile); err != nil {
		t.Fatalf("expected git worktree file %s to remain: %v", worktreeFile, err)
	}
}

func TestCleanKeepsRecentlyModifiedCachesOverCap(t *testing.T) {
	now := time.Date(2026, 12, 27, 0, 0, 0, 0, time.UTC)
	staleTime := now.Add(-7 * time.Hour)
	recentTime := now.Add(-5 * time.Hour)
	cacheRoot := t.TempDir()

	activeBucket := filepath.Join(cacheRoot, "cargo", "aa", "active")
	staleBucket := filepath.Join(cacheRoot, "cargo", "bb", "stale")
	activeFile := filepath.Join(activeBucket, "debug", "active.rlib")
	staleFile := filepath.Join(staleBucket, "debug", "stale.rlib")
	recentObject := filepath.Join(cacheRoot, "go-build", "00", "recent")
	staleObject := filepath.Join(cacheRoot, "go-build", "00", "stale")

	writeSparseFile(t, activeFile, 2*bytesPerGigabyte, recentTime)
	writeSparseFile(t, recentObject, 2*bytesPerGigabyte, recentTime)
	writeSparseFile(t, staleFile, 2*bytesPerGigabyte, staleTime)
	writeSparseFile(t, staleObject, 2*bytesPerGigabyte, staleTime)

	// Every directory looks stale, so only the nested file marks the active
	// bucket as recent.
	for _, dir := range []string{
		filepath.Dir(activeFile),
		activeBucket,
		filepath.Dir(staleFile),
		staleBucket,
	} {
		if err := os.Chtimes(dir, staleTime, staleTime); err != nil {
			t.Fatal(err)
		}
	}

	cfg := Config{
		CacheCaps: CacheCapsConfig{
			Roots: []string{cacheRoot},
			Rules: []CacheCapRule{
				{Name: "cargo", MaxGB: 1, Mode: modeSubdirs, BucketDepth: 2},
				{Name: "go-build", MaxGB: 1, Mode: modeFiles, BucketDepth: 1},
			},
		},
	}

	if _, err := Clean(context.Background(), cfg, now); err != nil {
		t.Fatalf("Clean() error = %v", err)
	}

	for _, path := range []string{activeFile, recentObject} {
		if _, err := os.Stat(path); err != nil {
			t.Errorf("expected recently modified %s to remain: %v", path, err)
		}
	}

	for _, path := range []string{staleBucket, staleObject} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Errorf("expected stale %s to be deleted, stat err = %v", path, err)
		}
	}
}

func TestEvictTrimsOnlySizeOnlyCachesToCap(t *testing.T) {
	now := time.Date(2026, 12, 28, 23, 0, 0, 0, time.UTC)
	cacheRoot := t.TempDir()
	oldestBucket := filepath.Join(cacheRoot, "cargo", "aa", "oldest")
	middleBucket := filepath.Join(cacheRoot, "cargo", "bb", "middle")
	newestBucket := filepath.Join(cacheRoot, "cargo", "cc", "newest")
	otherObject := filepath.Join(cacheRoot, "go-build", "00", "object")

	// Every entry is recent enough for the nightly protection window.
	modTimes := map[string]time.Time{
		oldestBucket: now.Add(-3 * time.Minute),
		middleBucket: now.Add(-2 * time.Minute),
		newestBucket: now.Add(-1 * time.Minute),
	}
	for bucket, modTime := range modTimes {
		writeSparseFile(t, filepath.Join(bucket, "lib.rlib"), bytesPerGigabyte, modTime)

		if err := os.Chtimes(bucket, modTime, modTime); err != nil {
			t.Fatal(err)
		}
	}

	writeSparseFile(t, otherObject, 4*bytesPerGigabyte, now.Add(-48*time.Hour))

	cfg := Config{
		CacheCaps: CacheCapsConfig{
			Roots: []string{cacheRoot},
			Rules: []CacheCapRule{
				{Name: "cargo", MaxGB: 2, Mode: modeSubdirs, BucketDepth: 2, SizeOnly: true},
				{Name: "go-build", MaxGB: 1, Mode: modeFiles, BucketDepth: 1},
			},
		},
	}

	report, err := Evict(context.Background(), cfg)
	if err != nil {
		t.Fatalf("Evict() error = %v", err)
	}

	if report.CacheEntriesTrimed != 1 || report.CacheBytesFreed != bytesPerGigabyte {
		t.Errorf("Evict() report = %+v, want 1 entry and 1 GiB", report)
	}

	if _, err := os.Stat(oldestBucket); !os.IsNotExist(err) {
		t.Errorf("expected oldest %s to be evicted, stat err = %v", oldestBucket, err)
	}

	for _, path := range []string{middleBucket, newestBucket, otherObject} {
		if _, err := os.Stat(path); err != nil {
			t.Errorf("expected %s to remain: %v", path, err)
		}
	}
}

func TestRenderUnitsIncludeConfiguredScheduleAndWatchPaths(t *testing.T) {
	schedule := ScheduleConfig{CleanHour: 3, CleanMinute: 15, EvictIntervalMinutes: 20}
	plist, err := RenderLaunchdCleanPlist("/home/u/.local/bin/dots", "/home/u/Logs", schedule)
	if err != nil {
		t.Fatalf("RenderLaunchdCleanPlist() error = %v", err)
	}

	if !strings.Contains(plist, "<integer>3</integer>") ||
		!strings.Contains(plist, "<integer>15</integer>") {
		t.Fatalf("unexpected launchd clean plist:\n%s", plist)
	}

	timer, err := RenderSystemdCleanTimer(schedule)
	if err != nil {
		t.Fatalf("RenderSystemdCleanTimer() error = %v", err)
	}

	if !strings.Contains(timer, "OnCalendar=*-*-* 03:15:00") {
		t.Fatalf("unexpected systemd timer:\n%s", timer)
	}

	evictPlist, err := RenderLaunchdEvictPlist("/home/u/dots", "/home/u/Logs", schedule)
	if err != nil {
		t.Fatalf("RenderLaunchdEvictPlist() error = %v", err)
	}

	if !strings.Contains(evictPlist, "<integer>1200</integer>") {
		t.Fatalf("unexpected launchd evict plist:\n%s", evictPlist)
	}

	evictTimer, err := RenderSystemdEvictTimer(schedule)
	if err != nil {
		t.Fatalf("RenderSystemdEvictTimer() error = %v", err)
	}

	if !strings.Contains(evictTimer, "OnUnitActiveSec=20min") {
		t.Fatalf("unexpected systemd evict timer:\n%s", evictTimer)
	}

	pathUnit, err := RenderSystemdLinksPath([]string{"/Volumes", "/mnt"})
	if err != nil {
		t.Fatalf("RenderSystemdLinksPath() error = %v", err)
	}

	if !strings.Contains(pathUnit, "PathChanged=/Volumes") ||
		!strings.Contains(pathUnit, "PathChanged=/mnt") {
		t.Fatalf("unexpected systemd path unit:\n%s", pathUnit)
	}
}

// writeSparseFile sets a large file size without writing that much data.
func writeSparseFile(t *testing.T, path string, size int64, modTime time.Time) {
	t.Helper()
	writeSizedFile(t, path, 0, modTime)

	if err := os.Truncate(path, size); err != nil {
		t.Fatal(err)
	}

	if err := os.Chtimes(path, modTime, modTime); err != nil {
		t.Fatal(err)
	}
}

func writeSizedFile(t *testing.T, path string, size int, modTime time.Time) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(path, make([]byte, size), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := os.Chtimes(path, modTime, modTime); err != nil {
		t.Fatal(err)
	}
}
