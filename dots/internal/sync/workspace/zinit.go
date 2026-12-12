package workspace

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"goodkind.io/.dotfiles/internal/cmdexec"
	"goodkind.io/.dotfiles/internal/runner"
	"goodkind.io/.dotfiles/internal/sync/common"
	"goodkind.io/.dotfiles/internal/telemetry"
	"goodkind.io/.dotfiles/internal/util"
)

var (
	errInvalidGitFile       = errors.New("invalid .git file")
	errUnsafeGitFilePath    = errors.New("unsafe .git file path")
	errZinitPluginsDetached = errors.New("one or more zinit plugins are detached")
	errZshUnavailable       = errors.New("zsh is not available")
)

// CleanupZinitCompletions removes broken completion symlinks.
//
// Sync checks links in Zinit's completions directory and preserves links
// that still resolve to a file.
//
// Example:
//
//	if err := CleanupZinitCompletions(ctx, logger); err != nil {
//		return err
//	}
func CleanupZinitCompletions(ctx context.Context, logger *telemetry.Logger) error {
	slog.InfoContext(ctx, "workspace: CleanupZinitCompletions")
	completionsDir := filepath.Join(filepath.Dir(util.ZinitDir()), "completions")
	entries, err := os.ReadDir(completionsDir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}

		slog.WarnContext(ctx, "workspace: reading zinit completions dir", "err", err)

		return fmt.Errorf("reading zinit completions dir: %w", err)
	}

	completionsRoot, err := os.OpenRoot(completionsDir)
	if err != nil {
		slog.WarnContext(ctx, "workspace: opening zinit completions dir", "err", err)

		return fmt.Errorf("opening zinit completions dir: %w", err)
	}
	defer closeRootWithWarning(completionsRoot, completionsDir)

	for _, entry := range entries {
		info, err := completionsRoot.Lstat(entry.Name())
		if err != nil {
			continue
		}

		if info.Mode()&os.ModeSymlink != 0 {
			if _, err := completionsRoot.Stat(entry.Name()); err != nil {
				_ = completionsRoot.Remove(entry.Name())
			}
		}
	}

	return nil
}

//go:embed update-zinit.zsh
var zinitUpdateScript string

func zinitMarkerValue(output string, marker string) (string, bool) {
	prefix := "[" + marker + ": "

	for line := range strings.SplitSeq(output, "\n") {
		trimmedLine := strings.TrimSpace(line)
		if strings.HasPrefix(trimmedLine, prefix) && strings.HasSuffix(trimmedLine, "]") {
			value := strings.TrimSuffix(strings.TrimPrefix(trimmedLine, prefix), "]")

			return value, true
		}
	}

	return "", false
}

func verifyZinitPlugins(ctx context.Context, pluginsDir string, logger *telemetry.Logger) error {
	entries, err := os.ReadDir(pluginsDir)
	if os.IsNotExist(err) {
		common.InfoContext(ctx, logger, "  [zinit-verify: ok]")

		return nil
	}

	if err != nil {
		slog.WarnContext(ctx, "workspace: read zinit plugins dir", "dir", pluginsDir, "err", err)

		return fmt.Errorf("reading zinit plugins dir %s: %w", pluginsDir, err)
	}

	verificationFailed := false

	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}

		pluginName := entry.Name()
		if pluginName == "custom" || pluginName == "_local---zinit" {
			continue
		}

		pluginDir := filepath.Join(pluginsDir, pluginName)
		isGitRepo, isDetached, err := zinitPluginGitState(pluginDir)
		if err != nil {
			slog.WarnContext(
				ctx,
				"workspace: check zinit plugin",
				"plugin",
				pluginName,
				"dir",
				pluginDir,
				"err",
				err,
			)

			return fmt.Errorf("checking zinit plugin %s: %w", pluginName, err)
		}

		if !isGitRepo {
			common.InfoContextf(ctx, logger, "  [zinit-verify] %s: not a git repo", pluginName)

			continue
		}

		if isDetached {
			common.WarnContextf(ctx, logger, "  [zinit-verify] %s: detached HEAD", pluginName)
			verificationFailed = true
		}
	}

	if verificationFailed {
		return errZinitPluginsDetached
	}

	common.InfoContext(ctx, logger, "  [zinit-verify: ok]")

	return nil
}

func zinitPluginGitState(pluginDir string) (bool, bool, error) {
	headPath, ok, err := zinitPluginHeadPath(pluginDir)
	if err != nil || !ok {
		return ok, false, err
	}

	headContent, err := os.ReadFile(headPath)
	if err != nil {
		slog.Warn("workspace: read zinit HEAD", "path", headPath, "err", err)

		return true, false, fmt.Errorf("reading git HEAD: %w", err)
	}

	headRef := strings.TrimSpace(string(headContent))

	return true, !strings.HasPrefix(headRef, "ref: "), nil
}

func zinitPluginHeadPath(pluginDir string) (string, bool, error) {
	pluginRoot, err := os.OpenRoot(pluginDir)
	if err != nil {
		slog.Warn("workspace: open zinit plugin root", "dir", pluginDir, "err", err)

		return "", false, fmt.Errorf("opening zinit plugin root %s: %w", pluginDir, err)
	}
	defer closeRootWithWarning(pluginRoot, pluginDir)

	gitInfo, err := pluginRoot.Stat(".git")
	if os.IsNotExist(err) {
		return "", false, nil
	}

	if err != nil {
		slog.Warn("workspace: stat zinit .git", "dir", pluginDir, "err", err)

		return "", false, fmt.Errorf("stat .git in %s: %w", pluginDir, err)
	}

	if gitInfo.IsDir() {
		return filepath.Join(pluginDir, ".git", "HEAD"), true, nil
	}

	gitFileContent, err := pluginRoot.ReadFile(".git")
	if err != nil {
		slog.Warn("workspace: read zinit .git file", "dir", pluginDir, "err", err)

		return "", true, fmt.Errorf("reading .git file: %w", err)
	}

	const gitDirPrefix = "gitdir: "
	gitDirLine := strings.TrimSpace(string(gitFileContent))
	if !strings.HasPrefix(gitDirLine, gitDirPrefix) {
		return "", true, errInvalidGitFile
	}

	gitDir := strings.TrimSpace(strings.TrimPrefix(gitDirLine, gitDirPrefix))
	if filepath.IsAbs(gitDir) {
		relativeGitDir, err := filepath.Rel(pluginDir, gitDir)
		if err != nil {
			slog.Warn(
				"workspace: relativize gitdir",
				"dir",
				pluginDir,
				"gitdir",
				gitDir,
				"err",
				err,
			)

			return "", true, fmt.Errorf("relativizing .git file path: %w", err)
		}

		gitDir = relativeGitDir
	}

	if !filepath.IsLocal(gitDir) {
		slog.Warn("workspace: unsafe gitdir", "dir", pluginDir, "gitdir", gitDir)

		return "", true, errUnsafeGitFilePath
	}

	return filepath.Join(pluginDir, filepath.Clean(gitDir), "HEAD"), true, nil
}

func closeRootWithWarning(root *os.Root, pluginDir string) {
	if err := root.Close(); err != nil {
		slog.Warn("workspace: close zinit plugin root", "dir", pluginDir, "err", err)
	}
}

// UpdateZinitPlugins updates Zinit and its plugins in one pass.
//
// Extensive sync runs UpdateZinitPlugins after validating the checkout.
// Zinit compiles stale plugins before sync verifies their Git state.
//
// Example:
//
//	if err := UpdateZinitPlugins(ctx, logger); err != nil {
//		return err
//	}
func UpdateZinitPlugins(ctx context.Context, logger *telemetry.Logger) error {
	if !runner.HasCommand("zsh") {
		return errZshUnavailable
	}

	cache, err := os.MkdirTemp("", "dots-zinit-completions-*")
	if err != nil {
		slog.WarnContext(ctx, "creating temporary completion directory", "err", err)

		return fmt.Errorf("creating temporary completion directory: %w", err)
	}
	defer os.RemoveAll(cache)

	output, err := cmdexec.OutputWithLoggerAndEnv(
		ctx,
		logger,
		zinitEnv(),
		"zsh",
		"-fc",
		zinitUpdateScript,
		"zsh",
		filepath.Join(util.ZinitDir(), zinitScriptFileName),
		filepath.Join(cache, ".zcompdump"),
	)
	if err != nil {
		slog.WarnContext(ctx, "workspace: updating Zinit and its plugins", "err", err)

		return fmt.Errorf("updating Zinit and its plugins: %w", err)
	}

	pluginsDir, ok := zinitMarkerValue(output, "zinit-plugins-dir")
	if !ok || !filepath.IsAbs(pluginsDir) {
		return errZinitPluginsDir
	}

	return verifyZinitPlugins(ctx, pluginsDir, logger)
}

const (
	zinitRepo           = "zdharma-continuum/zinit"
	zinitURL            = "https://github.com/" + zinitRepo
	zinitScriptFileName = "zinit.zsh"
	zinitTagFileName    = ".dots-release-tag"
)

var (
	errZinitPluginsDir = errors.New("expected Zinit to report an absolute plugin directory")
	errZinitUnknown    = errors.New(
		"unrecognized Zinit installation, inspect the directory before replacing it",
	)
	errZinitNested   = errors.New("choose a Zinit data directory outside a Git repository")
	errZinitOrigin   = errors.New("point the Zinit origin at github.com/" + zinitRepo)
	errZinitUpstream = errors.New("configure Zinit main to track origin/main")
	errZinitDirty    = errors.New("save local Zinit changes before updating")
	errZinitScript   = errors.New("expected a nonempty zinit.zsh file")
	zinitReleaseTag  = regexp.MustCompile(`^v?[0-9]+\.[0-9]+\.[0-9]+$`)
)

// InstallZinit installs a standalone checkout or migrates a release archive.
//
// Sync checks existing checkouts locally. When onlyIfMissing is false,
// sync also checks for local changes before an extensive update.
//
// Example:
//
//	if err := InstallZinit(ctx, true, logger); err != nil {
//		return err
//	}
func InstallZinit(ctx context.Context, onlyIfMissing bool, logger *telemetry.Logger) error {
	dir := util.ZinitDir()
	slog.InfoContext(ctx, "workspace: checking Zinit installation", "dir", dir)

	parent := filepath.Dir(dir)
	if err := checkZinitParent(parent); err != nil {
		return err
	}

	info, err := os.Lstat(dir)
	migrate := err == nil
	switch {
	case migrate && !info.IsDir():
		return zinitInstallError("checking", dir, errZinitUnknown)
	case migrate:
		if git, statErr := os.Lstat(filepath.Join(dir, ".git")); statErr == nil && git.IsDir() {
			return validateZinit(ctx, dir, !onlyIfMissing)
		} else if !os.IsNotExist(statErr) {
			return zinitInstallError("checking", dir, errZinitUnknown)
		}

		if err := checkZinitArchive(dir); err != nil {
			return err
		}
	case !os.IsNotExist(err):
		return zinitInstallError("checking Zinit directory", dir, err)
	}

	if err := os.MkdirAll(parent, 0o755); err != nil {
		return zinitInstallError("creating", parent, err)
	}

	staging, err := os.MkdirTemp(parent, "zinit-install-*")
	if err != nil {
		return zinitInstallError("staging Zinit under", parent, err)
	}
	defer os.RemoveAll(staging)

	if err := cmdexec.RunWithLoggerAndEnv(
		ctx,
		logger,
		zinitEnv(),
		"git",
		"clone",
		"--origin",
		"origin",
		"--branch",
		"main",
		zinitURL+".git",
		staging,
	); err != nil {
		return zinitInstallError("cloning", zinitRepo, err)
	}

	if err := validateZinit(ctx, staging, true); err != nil {
		return err
	}

	if err := cmdexec.RunWithLogger(
		ctx,
		logger,
		"zsh",
		"-fn",
		filepath.Join(staging, zinitScriptFileName),
	); err != nil {
		return zinitInstallError("checking Zinit syntax in", staging, err)
	}

	if err := ctx.Err(); err != nil {
		return zinitInstallError("installing Zinit in", dir, err)
	}

	return activateZinit(ctx, logger, staging, dir, migrate)
}

func zinitInstallError(action string, path string, err error) error {
	slog.Warn("workspace: installing Zinit", "action", action, "path", path, "err", err)

	return fmt.Errorf("%s %s: %w", action, path, err)
}

// Resolve the nearest existing ancestor before creating a staging directory.
func checkZinitParent(parent string) error {
	if !filepath.IsAbs(parent) {
		return zinitInstallError("checking", parent, errZinitNested)
	}

	for {
		resolved, err := filepath.EvalSymlinks(parent)
		if err == nil {
			parent = resolved

			break
		}

		if !os.IsNotExist(err) {
			return zinitInstallError("resolving Zinit parent", parent, err)
		}

		parent = filepath.Dir(parent)
	}

	for dir := parent; ; dir = filepath.Dir(dir) {
		if _, err := os.Lstat(filepath.Join(dir, ".git")); err == nil {
			return zinitInstallError("checking", dir, errZinitNested)
		} else if !os.IsNotExist(err) {
			return zinitInstallError("checking for a Git repository at", dir, err)
		}

		if dir == filepath.Dir(dir) {
			return nil
		}
	}
}

func checkZinitArchive(dir string) error {
	marker := filepath.Join(dir, zinitTagFileName)
	info, err := os.Lstat(marker)
	if err != nil || !info.Mode().IsRegular() {
		return zinitInstallError("checking", dir, errZinitUnknown)
	}

	tag, err := os.ReadFile(marker)
	if err != nil {
		return zinitInstallError("reading", marker, err)
	}

	if !zinitReleaseTag.MatchString(strings.TrimSpace(string(tag))) {
		return zinitInstallError("checking", dir, errZinitUnknown)
	}

	return checkZinitScript(dir)
}

func checkZinitScript(dir string) error {
	script := filepath.Join(dir, zinitScriptFileName)
	info, err := os.Lstat(script)
	if err != nil {
		return zinitInstallError("checking", script, err)
	}

	if !info.Mode().IsRegular() || info.Size() == 0 {
		return zinitInstallError("checking", script, errZinitScript)
	}

	return nil
}

// A Git hook can set repository paths that override Git's working directory.
func zinitEnv() []string {
	repositoryPaths := []string{
		"GIT_DIR",
		"GIT_WORK_TREE",
		"GIT_COMMON_DIR",
		"GIT_INDEX_FILE",
		"GIT_OBJECT_DIRECTORY",
		"GIT_ALTERNATE_OBJECT_DIRECTORIES",
	}

	return slices.DeleteFunc(
		os.Environ(),
		func(entry string) bool {
			key, _, _ := strings.Cut(entry, "=")

			return slices.Contains(repositoryPaths, key)
		},
	)
}

func validateZinit(ctx context.Context, dir string, requireClean bool) error {
	if err := checkZinitScript(dir); err != nil {
		return err
	}

	git := func(args ...string) (string, error) {
		output, err := cmdexec.OutputWithLoggerAndEnv(
			ctx,
			nil,
			zinitEnv(),
			"git",
			append([]string{"--no-optional-locks", "-C", dir}, args...)...,
		)

		return strings.TrimSpace(output), err
	}

	origin, err := git("config", "--local", "--get-all", "remote.origin.url")
	if err != nil {
		return zinitInstallError("reading Zinit origin in", dir, err)
	}

	switch strings.TrimSuffix(origin, ".git") {
	case zinitURL, "git@github.com:" + zinitRepo, "ssh://git@github.com/" + zinitRepo:
	default:
		return zinitInstallError("checking", dir, errZinitOrigin)
	}

	refs, err := git("rev-parse", "--symbolic-full-name", "HEAD", "@{upstream}")
	if err != nil || refs != "refs/heads/main\nrefs/remotes/origin/main" {
		return zinitInstallError("checking", dir, errZinitUpstream)
	}

	if requireClean {
		status, err := git("status", "--porcelain")
		if err != nil {
			return zinitInstallError("checking local Zinit changes in", dir, err)
		}

		if status != "" {
			return zinitInstallError("checking", dir, errZinitDirty)
		}
	}

	return nil
}

func activateZinit(
	ctx context.Context,
	logger *telemetry.Logger,
	staging string,
	dir string,
	migrate bool,
) error {
	slog.InfoContext(ctx, "workspace: activating Zinit", "dir", dir, "migrate", migrate)

	var backup string
	if migrate {
		root, err := os.MkdirTemp(filepath.Dir(dir), "zinit-backup-*")
		if err != nil {
			return zinitInstallError("creating Zinit backup for", dir, err)
		}

		backup = filepath.Join(root, filepath.Base(dir))
		if err := os.Rename(dir, backup); err != nil {
			return zinitInstallError("backing up", dir, err)
		}
	}

	if err := os.Rename(staging, dir); err != nil {
		if migrate {
			if restoreErr := os.Rename(backup, dir); restoreErr != nil {
				slog.ErrorContext(
					ctx,
					"workspace: restoring Zinit",
					"backup",
					backup,
					"err",
					restoreErr,
				)

				return fmt.Errorf(
					"installing Zinit: %w, restore %s manually: %w",
					err,
					backup,
					restoreErr,
				)
			}
		}

		return zinitInstallError("installing Zinit in", dir, err)
	}

	if migrate {
		common.InfoContextf(ctx, logger, "Previous Zinit installation: %s", backup)
	}

	return nil
}
