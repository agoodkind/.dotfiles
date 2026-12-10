package workspace

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"goodkind.io/.dotfiles/internal/cmdexec"
	"goodkind.io/.dotfiles/internal/runner"
	"goodkind.io/.dotfiles/internal/sync/common"
	"goodkind.io/.dotfiles/internal/sync/tools"
	"goodkind.io/.dotfiles/internal/telemetry"
	"goodkind.io/.dotfiles/internal/util"
)

var (
	errInvalidGitFile       = errors.New("invalid .git file")
	errUnsafeGitFilePath    = errors.New("unsafe .git file path")
	errZinitPluginsDetached = errors.New("one or more zinit plugins are detached")
	errZshUnavailable       = errors.New("zsh is not available")
)

// CleanupZinitCompletions removes dead symlinks from the zinit completions dir.
//
// The repair step invokes CleanupZinitCompletions to delete broken completion
// symlinks under ~/.local/share/zinit/completions.
//
// Example:
//
//	if err := CleanupZinitCompletions(ctx, logger); err != nil {
//		return err
//	}
func CleanupZinitCompletions(ctx context.Context, logger *telemetry.Logger) error {
	slog.InfoContext(ctx, "workspace: CleanupZinitCompletions")
	completionsDir := filepath.Join(
		os.Getenv(homeEnvKey),
		".local",
		"share",
		"zinit",
		"completions",
	)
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

const zinitUpdateScript = `
source "$1"

zsh -c 'source "$1"; zinit update --all --quiet' zsh "$1"
update_rc=$?
printf "[zinit-update-exit: %d]\n" "$update_rc"

zinit compile --all
compile_rc=$?
printf "[zinit-compile-exit: %d]\n" "$compile_rc"

plugins_dir="${ZINIT[PLUGINS_DIR]:-$HOME/.local/share/zinit/plugins}"
printf "[zinit-plugins-dir: %s]\n" "$plugins_dir"

(( compile_rc == 0 ))
`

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

func zinitUpdateExitFromOutput(output string) (int, bool) {
	value, ok := zinitMarkerValue(output, "zinit-update-exit")
	if !ok {
		return 0, false
	}

	exitCode, err := strconv.Atoi(value)
	if err != nil {
		return 0, false
	}

	return exitCode, true
}

func defaultZinitPluginsDir() string {
	return filepath.Join(os.Getenv(homeEnvKey), ".local", "share", "zinit", "plugins")
}

func verifyZinitPlugins(ctx context.Context, pluginsDir string, logger *telemetry.Logger) error {
	if pluginsDir == "" {
		pluginsDir = defaultZinitPluginsDir()
	}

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

// UpdateZinitPlugins updates and compiles all zinit plugins.
//
// Sync runs the embedded update script in zsh, then verifies plugin git state.
// InstallZinit must run first because the script sources the installed zinit.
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

	zinitPath := filepath.Join(util.ZinitDir(), "zinit.zsh")
	if _, err := os.Stat(zinitPath); err != nil {
		slog.WarnContext(ctx, "workspace: checking zinit.zsh", "err", err)

		return fmt.Errorf("checking zinit.zsh: %w", err)
	}

	output, err := cmdexec.OutputWithLogger(
		ctx,
		logger,
		"zsh",
		"-c",
		zinitUpdateScript,
		"zsh",
		zinitPath,
	)
	if err != nil {
		slog.WarnContext(ctx, "workspace: updating zinit plugins", "err", err)

		return fmt.Errorf("updating zinit plugins: %w", err)
	}

	pluginsDir, _ := zinitMarkerValue(output, "zinit-plugins-dir")
	if err := verifyZinitPlugins(ctx, pluginsDir, logger); err != nil {
		slog.WarnContext(ctx, "workspace: verifying zinit plugins", "err", err)

		return fmt.Errorf("verifying zinit plugins: %w", err)
	}

	if updateExitCode, ok := zinitUpdateExitFromOutput(output); ok && updateExitCode != 0 {
		common.InfoContext(
			ctx,
			logger,
			"  [zinit-update-status: ignored nonzero update exit after compile and verify]",
		)
	}

	return nil
}

const (
	zinitRepo           = "zdharma-continuum/zinit"
	zinitTagFileName    = ".dots-release-tag"
	zinitMaxFileBytes   = 64 * 1024 * 1024
	zinitScriptFileName = "zinit.zsh"
)

var (
	errZinitArchiveMissingScript    = errors.New("zinit archive does not contain zinit.zsh")
	errZinitArchiveUnsafePath       = errors.New("zinit archive entry escapes the install folder")
	errZinitArchiveUnsupportedEntry = errors.New(
		"zinit archive entry is not a regular file or folder",
	)
	errZinitArchiveFileTooLarge = errors.New("zinit archive file exceeds the 64 MiB size limit")
)

// InstallZinit installs the latest zinit release into util.ZinitDir.
//
// Sync calls InstallZinit before it updates zinit plugins. InstallZinit reads
// the release tag that the previous install recorded and downloads a release
// only when GitHub reports a different tag. With onlyIfMissing set,
// InstallZinit returns without a network request when zinit.zsh already exists.
//
// Example:
//
//	if err := InstallZinit(ctx, false, logger); err != nil {
//		return err
//	}
func InstallZinit(ctx context.Context, onlyIfMissing bool, logger *telemetry.Logger) error {
	zinitDir := util.ZinitDir()
	if onlyIfMissing {
		if _, err := os.Stat(filepath.Join(zinitDir, zinitScriptFileName)); err == nil {
			return nil
		}
	}

	tag, err := tools.LatestReleaseTag(ctx, zinitRepo)
	if err != nil {
		slog.WarnContext(ctx, "workspace: looking up zinit release", "err", err)

		return fmt.Errorf("looking up the latest zinit release: %w", err)
	}

	if installedZinitTag(zinitDir) == tag {
		common.InfoContextf(ctx, logger, "  zinit %s is up to date", tag)

		return nil
	}

	archiveURL := "https://github.com/" + zinitRepo + "/archive/refs/tags/" + tag + ".tar.gz"
	archivePath, err := tools.DownloadToTempFile(ctx, logger, archiveURL)
	if err != nil {
		slog.WarnContext(ctx, "workspace: downloading zinit", "tag", tag, "err", err)

		return fmt.Errorf("downloading zinit %s: %w", tag, err)
	}
	defer os.Remove(archivePath)

	if err := installZinitArchive(archivePath, zinitDir, tag); err != nil {
		slog.WarnContext(ctx, "workspace: installing zinit", "tag", tag, "err", err)

		return err
	}

	common.InfoContextf(ctx, logger, "  installed zinit %s", tag)

	return nil
}

func installedZinitTag(zinitDir string) string {
	content, err := os.ReadFile(filepath.Join(zinitDir, zinitTagFileName))
	if err != nil {
		return ""
	}

	return strings.TrimSpace(string(content))
}

// installZinitArchive unpacks a GitHub source archive into a new folder beside
// zinitDir and then renames that folder to zinitDir. A failed unpack leaves the
// previous install in place.
func installZinitArchive(archivePath string, zinitDir string, tag string) error {
	slog.Info("workspace: unpacking zinit release", "tag", tag, "destination", zinitDir)
	parentDir := filepath.Dir(zinitDir)
	if err := os.MkdirAll(parentDir, 0o755); err != nil {
		return zinitInstallError("creating", parentDir, err)
	}

	stagingDir, err := os.MkdirTemp(parentDir, "zinit-install-*")
	if err != nil {
		return zinitInstallError("creating a staging folder in", parentDir, err)
	}
	defer os.RemoveAll(stagingDir)

	if err := extractSourceArchive(archivePath, stagingDir); err != nil {
		return err
	}

	if _, err := os.Stat(filepath.Join(stagingDir, zinitScriptFileName)); err != nil {
		return errZinitArchiveMissingScript
	}

	tagPath := filepath.Join(stagingDir, zinitTagFileName)
	if err := os.WriteFile(tagPath, []byte(tag+"\n"), 0o600); err != nil {
		return zinitInstallError("writing", tagPath, err)
	}

	return replaceFolder(stagingDir, zinitDir)
}

func replaceFolder(newDir string, targetDir string) error {
	slog.Info("workspace: replacing zinit install", "destination", targetDir)
	retiredDir, err := os.MkdirTemp(filepath.Dir(targetDir), "zinit-retired-*")
	if err != nil {
		return zinitInstallError("creating a retired folder in", filepath.Dir(targetDir), err)
	}
	defer os.RemoveAll(retiredDir)

	retiredTarget := filepath.Join(retiredDir, filepath.Base(targetDir))
	if err := os.Rename(targetDir, retiredTarget); err != nil && !os.IsNotExist(err) {
		return zinitInstallError("moving aside the previous install in", targetDir, err)
	}

	if err := os.Rename(newDir, targetDir); err != nil {
		return zinitInstallError("moving the new install into", targetDir, err)
	}

	return nil
}

// extractSourceArchive unpacks a .tar.gz into destination without the
// archive's top folder, which GitHub names after the repository and tag. It
// writes through [os.Root], which refuses any path outside destination.
func extractSourceArchive(archivePath string, destination string) error {
	archiveFile, err := os.Open(filepath.Clean(archivePath))
	if err != nil {
		return zinitInstallError("opening", archivePath, err)
	}
	defer archiveFile.Close()

	gzipReader, err := gzip.NewReader(archiveFile)
	if err != nil {
		return zinitInstallError("reading gzip data in", archivePath, err)
	}
	defer gzipReader.Close()

	destinationRoot, err := os.OpenRoot(destination)
	if err != nil {
		return zinitInstallError("opening", destination, err)
	}
	defer destinationRoot.Close()

	tarReader := tar.NewReader(gzipReader)

	for {
		header, err := tarReader.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}

		if err != nil {
			return zinitInstallError("reading a tar entry in", archivePath, err)
		}

		if err := extractSourceArchiveEntry(tarReader, header, destinationRoot); err != nil {
			return err
		}
	}
}

func extractSourceArchiveEntry(
	tarReader *tar.Reader,
	header *tar.Header,
	destinationRoot *os.Root,
) error {
	_, relativePath, found := strings.Cut(header.Name, "/")
	relativePath = strings.TrimSuffix(relativePath, "/")
	if !found || relativePath == "" {
		return nil
	}

	if !filepath.IsLocal(relativePath) {
		return zinitInstallError("unpacking", header.Name, errZinitArchiveUnsafePath)
	}

	switch header.Typeflag {
	case tar.TypeDir:
		if err := destinationRoot.MkdirAll(relativePath, 0o755); err != nil {
			return zinitInstallError("creating", relativePath, err)
		}

		return nil
	case tar.TypeReg:
		return writeSourceArchiveFile(tarReader, destinationRoot, relativePath, header)
	default:
		return zinitInstallError("unpacking", header.Name, errZinitArchiveUnsupportedEntry)
	}
}

func writeSourceArchiveFile(
	tarReader *tar.Reader,
	destinationRoot *os.Root,
	relativePath string,
	header *tar.Header,
) error {
	if err := destinationRoot.MkdirAll(filepath.Dir(relativePath), 0o755); err != nil {
		return zinitInstallError("creating the folder for", relativePath, err)
	}

	targetFile, err := destinationRoot.OpenFile(
		relativePath,
		os.O_CREATE|os.O_WRONLY|os.O_TRUNC,
		header.FileInfo().Mode().Perm(),
	)
	if err != nil {
		return zinitInstallError("creating", relativePath, err)
	}

	written, err := io.Copy(targetFile, io.LimitReader(tarReader, zinitMaxFileBytes))
	if err == nil && written != header.Size {
		err = errZinitArchiveFileTooLarge
	}

	if err != nil {
		_ = targetFile.Close()

		return zinitInstallError("writing", relativePath, err)
	}

	if err := targetFile.Close(); err != nil {
		return zinitInstallError("closing", relativePath, err)
	}

	return nil
}

func zinitInstallError(action string, path string, err error) error {
	slog.Warn("workspace: installing zinit", "action", action, "path", path, "err", err)

	return fmt.Errorf("%s %s: %w", action, path, err)
}
