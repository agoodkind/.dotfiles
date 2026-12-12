// Package perf implements zsh startup performance log parsing and reporting.
package perf

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

type startupLog struct {
	TS          string             `json:"ts"`
	TTY         string             `json:"tty"`
	PID         int                `json:"pid"`
	TermProgram string             `json:"term_program"`
	Bypasses    bypassInfo         `json:"bypasses"`
	MS          timingInfo         `json:"ms"`
	Tree        []treeEntry        `json:"tree"`
	Deferred    []treeEntry        `json:"deferred"`
	Sections    map[string]float64 `json:"sections"`
	Syssnap     *string            `json:"syssnap"`
	Zprof       *string            `json:"zprof"`
}

type bypassInfo struct {
	PathHelperCached bool `json:"path_helper_cached"`
	LocaleBypassed   bool `json:"locale_bypassed"`
}

type timingInfo struct {
	PreZshrc    float64 `json:"pre_zshrc"`
	SystemZsh   float64 `json:"system_zsh"`
	ZshenvSelf  float64 `json:"zshenv_self"`
	TimePrompt  float64 `json:"time_prompt"`
	FirstPrecmd float64 `json:"first_precmd"`
	TimeReady   float64 `json:"time_ready"`
}

type treeEntry struct {
	Depth int     `json:"depth"`
	Label string  `json:"label"`
	MS    float64 `json:"ms"`
	Tag   string  `json:"tag,omitempty"`
}

type startupRecord struct {
	Path    string
	ModTime time.Time
	Raw     []byte
	Log     startupLog
}

type zprofEntry struct {
	Name  string
	Total float64
	Self  float64
	Calls string
}

var zprofLinePattern = regexp.MustCompile(`^\s+[0-9]+\)`)

// Summary prints Zsh startup times and a breakdown by function.
//
// Set global to select the latest startup across all terminals.
//
// Example:
//
//	if err := perf.Summary(os.Stdout, true); err != nil {
//		return err
//	}
func Summary(dst io.Writer, global bool) error {
	record, err := selectRecord(global)
	if err != nil {
		slog.Error("select startup record", "err", err)
		return err
	}

	var out strings.Builder
	fmt.Fprintf(&out, "shell startup: %.0f ms (time-to-prompt)\n", record.Log.MS.TimePrompt)
	out.WriteString(renderTree(record.Log.Tree, ""))

	zprofEntries := parseZprof(record.Log.Zprof)
	if len(zprofEntries) > 0 {
		fmt.Fprintf(&out, "    └── [zprof: %d functions]\n", len(zprofEntries))

		for idx, entry := range zprofEntries {
			branch := "├──"
			if idx == len(zprofEntries)-1 {
				branch = "└──"
			}

			callSuffix := "s"
			if entry.Calls == "1" {
				callSuffix = ""
			}

			fmt.Fprintf(
				&out,
				"        %s %-28s %6.2f ms self   %6.2f ms total   (%s call%s)\n",
				branch,
				entry.Name,
				entry.Self,
				entry.Total,
				entry.Calls,
				callSuffix,
			)
		}
	}

	if len(record.Log.Deferred) > 0 {
		out.WriteString("\ndeferred:\n")
		out.WriteString(renderTree(record.Log.Deferred, ""))
	}

	precmdGap := record.Log.MS.FirstPrecmd - record.Log.MS.TimePrompt
	ready := record.Log.MS.TimeReady
	if ready <= 0 {
		ready = record.Log.MS.FirstPrecmd
	}

	deferredTime := ready - record.Log.MS.FirstPrecmd
	if deferredTime < 0 {
		deferredTime = 0
	}

	out.WriteString("\ntimeline:\n")
	fmt.Fprintf(
		&out,
		"  prompt visible:      %6.0f ms  (end of .zshrc)\n",
		record.Log.MS.TimePrompt,
	)
	fmt.Fprintf(
		&out,
		"  first precmd:        %6.0f ms  (+%.0f ms zsh hook overhead)\n",
		record.Log.MS.FirstPrecmd,
		precmdGap,
	)
	fmt.Fprintf(
		&out,
		"  shell interactive:   %6.0f ms  (+%.0f ms deferred tiers)\n",
		ready,
		deferredTime,
	)

	fmt.Fprint(dst, out.String())

	return nil
}

// Log prints one Zsh startup record as JSON.
//
// Set global to select the latest startup across all terminals.
//
// Example:
//
//	if err := perf.Log(os.Stdout, true); err != nil {
//		return err
//	}
func Log(dst io.Writer, global bool) error {
	slog.Info("perf: log")
	record, err := selectRecord(global)
	if err != nil {
		slog.Error("select startup record", "err", err)
		return err
	}

	var obj json.RawMessage
	if err := json.Unmarshal(record.Raw, &obj); err != nil {
		slog.Error("decode startup log", "err", err)
		return fmt.Errorf("decode startup log: %w", err)
	}

	pretty, err := json.MarshalIndent(obj, "", "  ")
	if err != nil {
		slog.Error("format startup log", "err", err)
		return fmt.Errorf("format startup log: %w", err)
	}

	fmt.Fprintln(dst, string(pretty))

	return nil
}

// HistoryOptions selects the startup records and the output format.
type HistoryOptions struct {
	Slow bool
	All  bool
	JSON bool
	Last int
}

// History prints recent Zsh startup logs as a table or JSON.
//
// History limits the number of logs before filtering for slow startups.
//
// Example:
//
//	if err := perf.History(os.Stdout, perf.HistoryOptions{Last: 10}); err != nil {
//		return err
//	}
func History(dst io.Writer, options HistoryOptions) error {
	slog.Info("perf: history")
	decodeLimit := 0
	if !options.All && options.Last > 0 {
		decodeLimit = options.Last
	}

	records, total, err := loadRecords(decodeLimit)
	if err != nil {
		slog.Error("load startup records", "err", err)
		return err
	}

	if options.Slow {
		filtered := make([]startupRecord, 0, len(records))
		for _, record := range records {
			if record.Log.MS.PreZshrc > 100 || record.Log.MS.TimePrompt > 300 {
				filtered = append(filtered, record)
			}
		}

		records = filtered
	}

	if options.JSON {
		items := make([]json.RawMessage, 0, len(records))
		for _, record := range records {
			items = append(items, json.RawMessage(record.Raw))
		}

		pretty, err := json.MarshalIndent(items, "", "  ")
		if err != nil {
			slog.Error("encode history json", "err", err)
			return fmt.Errorf("encode history json: %w", err)
		}

		fmt.Fprintln(dst, string(pretty))

		return nil
	}

	printHistoryTable(dst, records, total)

	return nil
}

func printHistoryTable(dst io.Writer, records []startupRecord, total int) {
	fmt.Fprintf(
		dst,
		"%-18s %-10s %8s %8s %8s %8s %6s %6s  %s %s\n",
		"timestamp",
		"tty",
		"pre-rc",
		"prompt",
		"precmd",
		"ready",
		"ph",
		"locale",
		"by",
		"flags",
	)
	fmt.Fprintf(
		dst,
		"%-18s %-10s %8s %8s %8s %8s %6s %6s\n",
		"---------",
		"---",
		"------",
		"------",
		"------",
		"-----",
		"--",
		"------",
	)

	for _, record := range records {
		pathHelperMS := findTreeMS(record.Log.Tree, "path_helper", "path_helper_fork")
		localeMS := findTreeMS(record.Log.Tree, "combining/locale")
		flags := ""
		if record.Log.MS.PreZshrc > 100 {
			flags += "SLOW-PRE "
		}

		if record.Log.MS.TimePrompt > 300 {
			flags += "SLOW-PROMPT "
		}

		phFlag := "-"
		if record.Log.Bypasses.PathHelperCached {
			phFlag = "P"
		}

		locFlag := "-"
		if record.Log.Bypasses.LocaleBypassed {
			locFlag = "L"
		}

		by := phFlag + locFlag
		ts := record.Log.TS
		if len(ts) > 16 {
			ts = ts[:16]
		}

		fmt.Fprintf(
			dst,
			"%-18s %-10s %8.0f %8.0f %8.0f %8.0f %6.0f %6.0f  %s %s\n",
			ts,
			record.Log.TTY,
			record.Log.MS.PreZshrc,
			record.Log.MS.TimePrompt,
			record.Log.MS.FirstPrecmd,
			record.Log.MS.TimeReady,
			pathHelperMS,
			localeMS,
			by,
			flags,
		)
	}

	fmt.Fprintf(
		dst,
		"\n%d logs shown (of %d total).  --slow  --all  --last=N  --json\n",
		len(records),
		total,
	)
	fmt.Fprintln(dst, "by: P=path_helper cached  L=locale bypassed")
}

// ArmZprof requests function profiling on the next Zsh startup.
//
// Zsh reads the marker once and includes the profile in the startup log.
//
// Example:
//
//	if err := perf.ArmZprof(os.Stdout); err != nil {
//		return err
//	}
func ArmZprof(dst io.Writer) error {
	slog.Info("perf: arm-zprof")
	home, err := os.UserHomeDir()
	if err != nil {
		slog.Error("resolve home directory", "err", err)
		return fmt.Errorf("resolve home directory: %w", err)
	}

	path := filepath.Join(home, ".zsh_profile_next")
	if err := os.WriteFile(path, []byte{}, 0o600); err != nil {
		slog.Error("arm zprof", "err", err)
		return fmt.Errorf("arm zprof: %w", err)
	}

	fmt.Fprintln(
		dst,
		"zprof armed — open a new shell, then run zsh_perf to see function-level detail.",
	)

	return nil
}

// RebuildPathCache saves the macOS path_helper output for Zsh.
//
// The command also prints the cache path and contents.
//
// Example:
//
//	if err := perf.RebuildPathCache(ctx, os.Stdout); err != nil {
//		return err
//	}
func RebuildPathCache(ctx context.Context, dst io.Writer) error {
	slog.Info("perf: rebuild-path-cache")
	pathHelper := "/usr/libexec/path_helper"
	if _, err := os.Stat(pathHelper); err != nil {
		slog.Error("stat path_helper", "err", err)
		return fmt.Errorf("path_helper not found at %s", pathHelper)
	}

	output, err := exec.CommandContext(ctx, pathHelper, "-s").CombinedOutput()
	if err != nil {
		slog.Error("run path_helper", "err", err)
		return fmt.Errorf("run path_helper: %w", err)
	}

	home, err := os.UserHomeDir()
	if err != nil {
		slog.Error("resolve home directory", "err", err)
		return fmt.Errorf("resolve home directory: %w", err)
	}

	cacheDir := filepath.Join(home, ".cache", "zsh_startup")
	if err := os.MkdirAll(cacheDir, 0o755); err != nil {
		slog.Error("create path cache directory", "err", err)
		return fmt.Errorf("create path cache directory: %w", err)
	}

	cacheFile := filepath.Join(cacheDir, "path_cache.zsh")
	if err := os.WriteFile(cacheFile, output, 0o600); err != nil {
		slog.Error("write path cache", "err", err)
		return fmt.Errorf("write path cache: %w", err)
	}

	fmt.Fprintf(dst, "path cache rebuilt: %s\n", cacheFile)
	fmt.Fprintf(dst, "contents: %s\n", strings.TrimSpace(string(output)))

	return nil
}

func selectRecord(useGlobal bool) (startupRecord, error) {
	records, _, err := loadRecords(maxRecordsScanned)
	if err != nil {
		return startupRecord{}, err
	}

	if len(records) == 0 {
		return startupRecord{}, errors.New("no startup logs found")
	}

	if useGlobal {
		return records[0], nil
	}

	tty := currentTTYID()
	if tty == "" {
		return records[0], nil
	}

	for _, record := range records {
		if record.Log.TTY == tty {
			return record, nil
		}
	}

	return records[0], nil
}

// maxRecordsScanned bounds how many startup logs a single-record lookup will
// read. The startup directory holds one file per shell, so reading all of them
// to answer a question about the newest few is wasted work.
const maxRecordsScanned = 100

// candidate pairs a startup log path with its modification time, so the set can
// be ordered before any file is read.
type candidate struct {
	path    string
	modTime time.Time
}

// loadRecords returns the newest startup logs, most recent first, along with
// how many logs exist in total.
//
// Ordering happens on modification time alone, so only the logs the caller
// actually needs are read and decoded. A limit of zero or less reads all of
// them.
func loadRecords(limit int) ([]startupRecord, int, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		slog.Error("resolve home directory", "err", err)
		return nil, 0, fmt.Errorf("resolve home directory: %w", err)
	}

	pattern := filepath.Join(home, ".cache", "zsh_startup", "*.json")
	paths, err := filepath.Glob(pattern)
	if err != nil {
		slog.Error("list startup logs", "err", err)
		return nil, 0, fmt.Errorf("list startup logs: %w", err)
	}

	candidates := make([]candidate, 0, len(paths))
	for _, path := range paths {
		if filepath.Base(path) == "latest.json" {
			continue
		}

		info, err := os.Stat(path)
		if err != nil {
			continue
		}

		candidates = append(candidates, candidate{path: path, modTime: info.ModTime()})
	}

	sort.Slice(
		candidates,
		func(i, j int) bool {
			if candidates[i].modTime.Equal(candidates[j].modTime) {
				return candidates[i].path > candidates[j].path
			}

			return candidates[i].modTime.After(candidates[j].modTime)
		},
	)

	total := len(candidates)
	if limit > 0 && total > limit {
		candidates = candidates[:limit]
	}

	records := make([]startupRecord, 0, len(candidates))
	for _, item := range candidates {
		raw, err := os.ReadFile(item.path)
		if err != nil {
			continue
		}

		var log startupLog
		if err := json.Unmarshal(raw, &log); err != nil {
			continue
		}

		records = append(
			records,
			startupRecord{
				Path:    item.path,
				ModTime: item.modTime,
				Raw:     raw,
				Log:     log,
			},
		)
	}

	return records, total, nil
}

func currentTTYID() string {
	tty := strings.TrimSpace(os.Getenv("TTY"))
	if tty == "" {
		return ""
	}

	return strings.ReplaceAll(filepath.Base(tty), "/", "-")
}

func renderTree(entries []treeEntry, prefix string) string {
	if len(entries) == 0 {
		return ""
	}

	leftParts := make([]string, len(entries))
	maxLeft := 0

	for idx, entry := range entries {
		isLastSibling := true

		for lookIdx := idx + 1; lookIdx < len(entries); lookIdx++ {
			lookDepth := entries[lookIdx].Depth
			if lookDepth == entry.Depth {
				isLastSibling = false
				break
			}

			if lookDepth < entry.Depth {
				break
			}
		}

		var indent strings.Builder

		for ancestorDepth := range entry.Depth {
			if ancestorHasSibling(idx, ancestorDepth, entries) {
				indent.WriteString("│   ")
			} else {
				indent.WriteString("    ")
			}
		}

		branch := "├──"
		if isLastSibling {
			branch = "└──"
		}

		left := prefix + indent.String() + branch + " " + entry.Label
		leftParts[idx] = left
		if width := visualWidth(left); width > maxLeft {
			maxLeft = width
		}
	}

	padTarget := maxLeft + 2
	var out strings.Builder

	for idx, entry := range entries {
		left := leftParts[idx]
		pad := padTarget - visualWidth(left)
		pad = max(pad, 1)
		suffix := ""
		if entry.Tag != "" {
			suffix = fmt.Sprintf("  (%s)", entry.Tag)
		}

		fmt.Fprintf(&out, "%s%s%5.1f ms%s\n", left, strings.Repeat(" ", pad), entry.MS, suffix)
	}

	return out.String()
}

func ancestorHasSibling(idx int, ancestorDepth int, entries []treeEntry) bool {
	for lookIdx := idx + 1; lookIdx < len(entries); lookIdx++ {
		lookDepth := entries[lookIdx].Depth
		if lookDepth == ancestorDepth {
			return true
		}

		if lookDepth < ancestorDepth {
			return false
		}
	}

	return false
}

func visualWidth(value string) int {
	replacer := strings.NewReplacer("│", " ", "├", " ", "└", " ", "─", " ")
	return utf8.RuneCountInString(replacer.Replace(value))
}

func parseZprof(raw *string) []zprofEntry {
	if raw == nil || *raw == "" {
		return nil
	}

	lines := strings.Split(*raw, "\n")
	sepCount := 0
	entries := make([]zprofEntry, 0)

	for _, line := range lines {
		if strings.HasPrefix(line, "--") {
			sepCount++
			if sepCount >= 2 {
				break
			}

			continue
		}

		if sepCount != 1 || !zprofLinePattern.MatchString(line) {
			continue
		}

		fields := strings.Fields(line)
		if len(fields) < 9 {
			continue
		}

		total, err := parseFloat(fields[2])
		if err != nil {
			continue
		}

		self, err := parseFloat(fields[5])
		if err != nil {
			continue
		}

		entries = append(
			entries,
			zprofEntry{
				Name:  strings.Join(fields[8:], " "),
				Total: total,
				Self:  self,
				Calls: fields[1],
			},
		)
	}

	return entries
}

func parseFloat(value string) (float64, error) {
	var parsed float64
	if _, err := fmt.Sscanf(value, "%f", &parsed); err != nil {
		slog.Warn("perf: parseFloat: failed to parse value", "value", value, "err", err)
		return 0, fmt.Errorf("parsing float %q: %w", value, err)
	}

	return parsed, nil
}

func findTreeMS(entries []treeEntry, labels ...string) float64 {
	for _, entry := range entries {
		if slices.Contains(labels, entry.Label) {
			return entry.MS
		}
	}

	return 0
}
