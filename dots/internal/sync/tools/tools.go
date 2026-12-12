// Package tools implements custom tool installation during sync.
package tools

import (
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"time"

	"goodkind.io/.dotfiles/internal/catalog"
	"goodkind.io/.dotfiles/internal/cmdexec"
	"goodkind.io/.dotfiles/internal/runner"
	"goodkind.io/.dotfiles/internal/sync/common"
	"goodkind.io/.dotfiles/internal/telemetry"
)

type installMethod string

const (
	homeEnvKey                               = "HOME"
	installMethodScript        installMethod = "script"
	installMethodCargo         installMethod = "cargo"
	installMethodGitHubRelease installMethod = "github-release"
	installMethodGHExtension   installMethod = "gh-extension"
	installMethodGHSkill       installMethod = "gh-skill"
)

var (
	errToolCatalog     = errors.New("cannot load custom tools, check the dotfiles catalog")
	errToolDeclaration = errors.New("set id and bin without a directory")
	errToolMethod      = errors.New("unknown install method")
	errLatestVersion   = errors.New("cannot determine the latest version")
	errMissingBinary   = errors.New("cannot find installed executable")
	errVersionTooOld   = errors.New("installed version does not meet the requirement")
	errMissingVersion  = errors.New("command did not report a version number")
)

// InstallCustomTools installs missing tools and enforces minimum versions.
//
// Extensive sync also checks for upgrades. Strict mode stops at the first
// failure. Otherwise, sync continues and reports all tool failures.
//
// Example:
//
//	err := InstallCustomTools(ctx, dotfiles, strict, extensive, logger)
//	if err != nil {
//		return err
//	}
func InstallCustomTools(
	ctx context.Context,
	_ string,
	strictMode bool,
	extensive bool,
	logger *telemetry.Logger,
) error {
	entries := catalog.DefaultToolDeclarations()
	if entries == nil {
		return errToolCatalog
	}

	return runCustomTools(ctx, entries, strictMode, extensive, logger)
}

type githubRelease struct {
	TagName string `json:"tag_name"`
	Assets  []struct {
		Name               string `json:"name"`
		BrowserDownloadURL string `json:"browser_download_url"`
	} `json:"assets"`
}

type crateResponse struct {
	Crate struct {
		MaxVersion string `json:"max_version"`
	} `json:"crate"`
}

func runCustomTools(
	ctx context.Context,
	entries []catalog.ToolDeclaration,
	strictMode bool,
	extensive bool,
	logger *telemetry.Logger,
) error {
	var failures []error
	var skipped []string

	for _, tool := range entries {
		if !isPlatformAllowed(tool) {
			continue
		}

		if installMethod(tool.InstallMethod) == installMethodCargo &&
			!strictMode && os.Getenv("GITHUB_ACTIONS") == "true" {
			skipped = append(skipped, tool.ID)

			continue
		}

		if err := installCustomTool(ctx, tool, extensive, logger); err != nil {
			failures = append(failures, fmt.Errorf("%s: %w", tool.ID, err))
			logger.WarnContextWithErr(ctx, "  "+tool.ID+": failed", err)
			if strictMode || ctx.Err() != nil {
				break
			}
		}
	}

	if len(skipped) > 0 {
		message := "Non-strict GitHub Actions skipped Cargo tools: " + strings.Join(skipped, ", ")
		logger.InfoContext(ctx, message)
	}

	if len(failures) > 0 {
		slog.WarnContext(ctx, "custom tool installation failed", "failures", len(failures))
	}

	return errors.Join(failures...)
}

func installCustomTool(
	ctx context.Context,
	tool catalog.ToolDeclaration,
	extensive bool,
	logger *telemetry.Logger,
) error {
	if tool.ID == "" || !filepath.IsLocal(tool.Bin) || filepath.Base(tool.Bin) != tool.Bin {
		return errToolDeclaration
	}

	switch installMethod(tool.InstallMethod) {
	case installMethodGHExtension:
		return installGHExtension(ctx, tool, extensive, logger)
	case installMethodGHSkill:
		return installGHSkill(ctx, tool, extensive, logger)
	case installMethodScript, installMethodCargo, installMethodGitHubRelease:
	default:
		slog.WarnContext(ctx, "unknown tool installer", "method", tool.InstallMethod)

		return fmt.Errorf("%w: %q", errToolMethod, tool.InstallMethod)
	}

	current, err := getCurrentToolVersion(ctx, tool, logger)
	if err != nil {
		return err
	}

	required := normalizeSemver(tool.MinimumVersion)
	if current != "" && (required == "" || common.VersionAtLeast(current, required)) {
		if !extensive {
			logger.InfoContext(ctx, "  "+tool.ID+" is installed ("+current+")")

			return nil
		}

		latest, err := resolveLatestVersion(ctx, tool)
		if err != nil {
			return err
		}

		if latest == "" {
			return errLatestVersion
		}

		if shouldSkipToolUpgrade(current, latest) {
			logger.InfoContext(ctx, "  "+tool.ID+" is up to date ("+current+")")

			return nil
		}

		required = normalizeSemver(latest)
	}

	if err := runToolInstall(ctx, tool, logger); err != nil {
		return err
	}

	installed, err := getCurrentToolVersion(ctx, tool, logger)
	if err != nil {
		return err
	}

	if installed == "" {
		return fmt.Errorf("%w: %s", errMissingBinary, tool.Bin)
	}

	if required != "" && !common.VersionAtLeast(installed, required) {
		return fmt.Errorf("%w: need %s or later, found %s", errVersionTooOld, required, installed)
	}

	return nil
}

func runToolInstall(
	ctx context.Context,
	tool catalog.ToolDeclaration,
	logger *telemetry.Logger,
) error {
	logger.InfoContext(ctx, "  installing "+tool.ID)
	switch installMethod(tool.InstallMethod) {
	case installMethodScript:
		return installToolFromScript(ctx, tool.ID, tool.ScriptURL, tool.ScriptArgs, logger)
	case installMethodCargo:
		return installToolViaCargo(ctx, tool, logger)
	case installMethodGitHubRelease:
		return installToolFromGitHubRelease(
			ctx,
			tool.ID,
			tool.Bin,
			tool.Repo,
			resolveOSTag(tool),
			resolveArchTag(tool),
			tool.ArchiveExt,
			logger,
		)
	case installMethodGHExtension, installMethodGHSkill:
		return errToolMethod
	}

	return errToolMethod
}

func isPlatformAllowed(tool catalog.ToolDeclaration) bool {
	if len(tool.Platforms) == 0 {
		return true
	}

	return slices.Contains(tool.Platforms, runtime.GOOS)
}

func resolveOSTag(tool catalog.ToolDeclaration) string {
	if runtime.GOOS == "darwin" {
		return tool.OSDarwin
	}

	return tool.OSLinux
}

func resolveArchTag(tool catalog.ToolDeclaration) string {
	if runtime.GOARCH == "amd64" {
		return tool.ArchAMD64
	}

	return tool.ArchARM64
}

func shouldSkipToolUpgrade(current, target string) bool {
	if current == "" || target == "" {
		return false
	}

	return common.VersionAtLeast(current, normalizeSemver(target))
}

var toolVersionPattern = regexp.MustCompile(`\d+\.\d+(?:\.\d+)?`)

func getCurrentToolVersion(
	ctx context.Context,
	tool catalog.ToolDeclaration,
	logger *telemetry.Logger,
) (string, error) {
	binary, err := exec.LookPath(tool.Bin)
	if errors.Is(err, exec.ErrNotFound) {
		dirs := []string{filepath.Join(os.Getenv(homeEnvKey), ".local", "bin")}
		if installMethod(tool.InstallMethod) == installMethodCargo {
			dirs = cargoBinDirs()
		}

		for _, dir := range dirs {
			candidate := filepath.Join(dir, tool.Bin)
			if isExecutableFile(candidate) {
				binary = candidate

				break
			}
		}

		if binary == "" {
			return "", nil
		}
	} else if err != nil {
		slog.WarnContext(ctx, "locating custom tool", "tool", tool.Bin, "err", err)

		return "", fmt.Errorf("locating %s: %w", tool.Bin, err)
	}

	output, err := cmdexec.OutputWithLogger(ctx, logger, binary, "--version")
	if err != nil {
		slog.WarnContext(ctx, "reading custom tool version", "tool", binary, "err", err)

		return "", fmt.Errorf("reading %s version: %w", binary, err)
	}

	version := toolVersionPattern.FindString(output)
	if version == "" {
		return "", fmt.Errorf("%s --version: %w", binary, errMissingVersion)
	}

	return version, nil
}

func resolveLatestVersion(ctx context.Context, tool catalog.ToolDeclaration) (string, error) {
	if tool.Version != "" {
		return tool.Version, nil
	}

	if tool.Repo != "" {
		return getLatestGitHubVersion(ctx, tool.Repo)
	}

	if tool.CrateName != "" {
		return getLatestCrateVersion(ctx, tool.CrateName)
	}

	return "", nil
}

func installToolViaCargo(
	ctx context.Context,
	tool catalog.ToolDeclaration,
	logger *telemetry.Logger,
) error {
	crateName := tool.CrateName
	if tool.Version != "" {
		crateName += "@" + tool.Version
	}

	if err := cmdexec.RunWithLogger(
		ctx,
		logger,
		CargoExecutable(),
		"install",
		crateName,
		"--locked",
	); err != nil {
		slog.WarnContext(
			ctx,
			"tools: installToolViaCargo failed",
			"crate",
			tool.CrateName,
			"err",
			err,
		)

		return fmt.Errorf("running cargo install %s: %w", tool.CrateName, err)
	}

	return nil
}

// CargoExecutable locates Cargo during bootstrap.
//
// A restricted PATH can omit Cargo after installation. Check PATH first,
// then $CARGO_HOME/bin and $HOME/.cargo/bin. Return the command name if
// lookup fails so process startup reports the missing dependency.
//
// Example:
//
//	cmd := exec.CommandContext(ctx, CargoExecutable(), "--version")
func CargoExecutable() string {
	if resolved, err := exec.LookPath("cargo"); err == nil {
		return resolved
	}

	for _, dir := range cargoBinDirs() {
		candidate := filepath.Join(dir, "cargo")
		if isExecutableFile(candidate) {
			return candidate
		}
	}

	return "cargo"
}

// CargoAvailable reports whether bootstrap can run Cargo.
//
// Check both PATH and the directories CargoExecutable searches when
// a toolchain installation has not yet updated PATH.
//
// Example:
//
//	if CargoAvailable() {
//		fmt.Println(CargoExecutable())
//	}
func CargoAvailable() bool {
	return CargoExecutable() != "cargo"
}

func cargoBinDirs() []string {
	var dirs []string

	if cargoHome := os.Getenv("CARGO_HOME"); cargoHome != "" {
		dirs = append(dirs, filepath.Join(cargoHome, "bin"))
	}

	if home := os.Getenv(homeEnvKey); home != "" {
		dirs = append(dirs, filepath.Join(home, ".cargo", "bin"))
	}

	return dirs
}

func isExecutableFile(candidate string) bool {
	if !filepath.IsAbs(candidate) {
		return false
	}

	_, err := exec.LookPath(candidate)

	return err == nil
}

func installToolFromScript(
	ctx context.Context,
	name string,
	scriptURL string,
	args []string,
	logger *telemetry.Logger,
) error {
	slog.InfoContext(ctx, "tools: installToolFromScript")
	logger.InfoContext(ctx, "  installing "+name)
	scriptPath, err := downloadToTempFile(ctx, scriptURL)
	if err != nil {
		return err
	}
	defer os.Remove(scriptPath)
	homeDir, err := os.UserHomeDir()
	if err != nil {
		slog.WarnContext(
			ctx,
			"tools: installToolFromScript home dir failed",
			"name",
			name,
			"err",
			err,
		)

		return fmt.Errorf("resolving home directory for %s: %w", name, err)
	}

	localBin := filepath.Join(homeDir, ".local", "bin")
	if err := os.MkdirAll(localBin, 0o755); err != nil {
		slog.WarnContext(
			ctx,
			"tools: installToolFromScript mkdir local bin failed",
			"name",
			name,
			"err",
			err,
		)

		return fmt.Errorf("creating local bin for %s: %w", name, err)
	}

	expandedArgs := expandScriptArgs(args)
	cmdArgs := append([]string{scriptPath}, expandedArgs...)
	if err := cmdexec.RunWithLogger(ctx, logger, "sh", cmdArgs...); err != nil {
		slog.WarnContext(ctx, "tools: installToolFromScript run failed", "name", name, "err", err)

		return fmt.Errorf("running install script for %s: %w", name, err)
	}

	return nil
}

func expandScriptArgs(args []string) []string {
	expandedArgs := make([]string, 0, len(args))
	home := os.Getenv(homeEnvKey)

	for _, arg := range args {
		expandedArg := strings.ReplaceAll(arg, "${HOME}", home)
		expandedArg = strings.ReplaceAll(expandedArg, "$HOME", home)
		expandedArgs = append(expandedArgs, expandedArg)
	}

	return expandedArgs
}

func installToolFromGitHubRelease(
	ctx context.Context,
	name string,
	bin string,
	repo string,
	osTag string,
	archTag string,
	ext string,
	logger *telemetry.Logger,
) error {
	slog.InfoContext(ctx, "tools: installToolFromGitHubRelease")
	release, err := fetchLatestRelease(ctx, repo)
	if err != nil {
		return err
	}

	var assetURL string

	for _, asset := range release.Assets {
		if strings.Contains(asset.Name, osTag) && strings.Contains(asset.Name, archTag) &&
			strings.HasSuffix(asset.Name, ext) {
			assetURL = asset.BrowserDownloadURL

			break
		}
	}

	if assetURL == "" {
		return fmt.Errorf("no asset found for %s", name)
	}

	localPath, err := downloadToTempFile(ctx, assetURL)
	if err != nil {
		return err
	}
	defer os.Remove(localPath)

	return installToolArtifact(ctx, logger, bin, localPath)
}

// githubToken checks GITHUB_TOKEN and GH_TOKEN before asking GitHub CLI
// for credentials when a background shell lacks either variable.
func githubToken(ctx context.Context) string {
	if token := os.Getenv("GITHUB_TOKEN"); token != "" {
		return token
	}

	if token := os.Getenv("GH_TOKEN"); token != "" {
		return token
	}

	if _, err := exec.LookPath("gh"); err != nil {
		slog.DebugContext(
			ctx,
			"github token: no GITHUB_TOKEN/GH_TOKEN and gh not on PATH; requests will be unauthenticated",
		)

		return ""
	}

	out, err := exec.CommandContext(ctx, "gh", "auth", "token").Output()
	if err != nil {
		slog.DebugContext(
			ctx,
			"github token: gh auth token failed; requests will be unauthenticated",
			"err",
			err,
		)

		return ""
	}

	return strings.TrimSpace(string(out))
}

func fetchLatestRelease(ctx context.Context, repo string) (githubRelease, error) {
	var rel githubRelease
	req, err := http.NewRequestWithContext(
		ctx,
		http.MethodGet,
		"https://api.github.com/repos/"+repo+"/releases/latest",
		nil,
	)
	if err != nil {
		slog.ErrorContext(ctx, "creating github request", "repo", repo, "err", err)

		return rel, fmt.Errorf("creating github request for %s: %w", repo, err)
	}

	req.Header.Set("Accept", "application/vnd.github.v3+json")
	req.Header.Set("User-Agent", "dots")
	if token := githubToken(ctx); token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}

	client := &http.Client{Timeout: 120 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return rel, fmt.Errorf("executing github request for %s: %w", repo, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(resp.Body)

		return rel, fmt.Errorf(
			"github api error %d: %s",
			resp.StatusCode,
			strings.TrimSpace(string(body)),
		)
	}

	if err := json.NewDecoder(resp.Body).Decode(&rel); err != nil {
		return rel, fmt.Errorf("decoding github response for %s: %w", repo, err)
	}

	return rel, nil
}

func getLatestGitHubVersion(ctx context.Context, repo string) (string, error) {
	release, err := fetchLatestRelease(ctx, repo)
	if err != nil {
		return "", err
	}

	return normalizeSemver(release.TagName), nil
}

func getLatestCrateVersion(ctx context.Context, crateName string) (string, error) {
	client := &http.Client{Timeout: 120 * time.Second}
	req, err := http.NewRequestWithContext(
		ctx,
		http.MethodGet,
		"https://crates.io/api/v1/crates/"+crateName,
		nil,
	)
	if err != nil {
		slog.ErrorContext(ctx, "creating crates request", "crate", crateName, "err", err)

		return "", fmt.Errorf("creating crates request for %s: %w", crateName, err)
	}

	req.Header.Set("User-Agent", "dots (+https://goodkind.io/dots)")
	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("executing crates request for %s: %w", crateName, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(resp.Body)

		return "", fmt.Errorf(
			"crates api error %d: %s",
			resp.StatusCode,
			strings.TrimSpace(string(body)),
		)
	}

	var payload crateResponse
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return "", fmt.Errorf("decoding crates response for %s: %w", crateName, err)
	}

	return normalizeSemver(payload.Crate.MaxVersion), nil
}

func normalizeSemver(value string) string {
	value = strings.TrimSpace(value)
	value = strings.TrimPrefix(value, "v")

	return value
}

func installToolArtifact(
	ctx context.Context,
	logger *telemetry.Logger,
	tool string,
	artifactPath string,
) error {
	slog.InfoContext(ctx, "tools: installToolArtifact")
	switch {
	case strings.HasSuffix(artifactPath, ".deb") || strings.HasSuffix(artifactPath, ".rpm"):
		command := "sudo"
		args := []string{"dpkg", "-i", artifactPath}
		if os.Geteuid() == 0 || !runnerHasSudo() {
			command = "dpkg"
			args = []string{"-i", artifactPath}
		}

		if err := cmdexec.RunWithLogger(ctx, logger, command, args...); err != nil {
			slog.WarnContext(
				ctx,
				"tools: installToolArtifact dpkg failed",
				"artifact",
				filepath.Base(artifactPath),
				"err",
				err,
			)

			return fmt.Errorf("installing deb/rpm package %s: %w", filepath.Base(artifactPath), err)
		}

		return nil
	case strings.HasSuffix(artifactPath, ".gz") && !strings.Contains(artifactPath, ".tar"):
		return installGzipToolArtifact(ctx, tool, artifactPath)
	case strings.HasSuffix(
		artifactPath,
		".zip",
	) || strings.HasSuffix(artifactPath, ".tar.gz") || strings.HasSuffix(artifactPath, ".tar.xz"):
		tmpDir, err := os.MkdirTemp("", "dotfiles-tool-*")
		if err != nil {
			slog.WarnContext(ctx, "tools: installToolArtifact mkdirtemp failed", "err", err)

			return fmt.Errorf("creating temp directory: %w", err)
		}
		defer os.RemoveAll(tmpDir)

		switch {
		case strings.HasSuffix(artifactPath, ".zip"):
			if err := cmdexec.RunWithLogger(
				ctx,
				logger,
				"unzip",
				"-o",
				artifactPath,
				"-d",
				tmpDir,
			); err != nil {
				slog.WarnContext(ctx, "tools: installToolArtifact unzip failed", "err", err)

				return fmt.Errorf("extracting zip archive: %w", err)
			}
		case strings.HasSuffix(artifactPath, ".xz"):
			if err := cmdexec.RunWithLogger(
				ctx,
				logger,
				"tar",
				"xJf",
				artifactPath,
				"-C",
				tmpDir,
			); err != nil {
				slog.WarnContext(ctx, "tools: installToolArtifact tar xz failed", "err", err)

				return fmt.Errorf("extracting xz archive: %w", err)
			}
		default:
			if err := cmdexec.RunWithLogger(
				ctx,
				logger,
				"tar",
				"xzf",
				artifactPath,
				"-C",
				tmpDir,
			); err != nil {
				slog.WarnContext(ctx, "tools: installToolArtifact tar gz failed", "err", err)

				return fmt.Errorf("extracting tar archive: %w", err)
			}
		}

		return installFromDir(tool, tmpDir)
	default:
		return fmt.Errorf("unsupported artifact type for %s", filepath.Base(artifactPath))
	}
}

func installGzipToolArtifact(ctx context.Context, tool, artifactPath string) error {
	homeDir, err := os.UserHomeDir()
	if err != nil {
		slog.WarnContext(ctx, "tools: installToolArtifact home dir failed", "err", err)

		return fmt.Errorf("resolving home directory: %w", err)
	}

	binPath := filepath.Join(homeDir, ".local", "bin", tool)
	if err := os.MkdirAll(filepath.Dir(filepath.Clean(binPath)), 0o755); err != nil {
		slog.WarnContext(ctx, "tools: installToolArtifact mkdir bin failed", "err", err)

		return fmt.Errorf("creating bin directory: %w", err)
	}

	return decompressGzipBinary(artifactPath, binPath)
}

func decompressGzipBinary(source, destination string) error {
	slog.Info("tools: decompressGzipBinary")
	input, err := os.Open(source)
	if err != nil {
		slog.Warn("tools: decompressGzipBinary open failed", "source", source, "err", err)

		return fmt.Errorf("opening gzip file %s: %w", source, err)
	}
	defer input.Close()
	reader, err := gzip.NewReader(input)
	if err != nil {
		return fmt.Errorf("creating gzip reader: %w", err)
	}
	defer reader.Close()

	if err := os.MkdirAll(filepath.Dir(filepath.Clean(destination)), 0o755); err != nil {
		return fmt.Errorf("creating destination directory: %w", err)
	}

	output, err := os.Create(filepath.Clean(destination))
	if err != nil {
		return fmt.Errorf("creating destination file %s: %w", destination, err)
	}
	defer output.Close()
	const maxDecompressSize = 512 * 1024 * 1024 // 512MB
	if _, err := io.Copy(output, io.LimitReader(reader, maxDecompressSize)); err != nil {
		return fmt.Errorf("decompressing gzip data: %w", err)
	}

	if err := os.Chmod(filepath.Clean(destination), 0o755); err != nil {
		return fmt.Errorf("setting permissions on %s: %w", destination, err)
	}

	return nil
}

func installFromDir(tool, dir string) error {
	homeDir, err := os.UserHomeDir()
	if err != nil {
		slog.Warn("tools: installFromDir home dir failed", "err", err)

		return fmt.Errorf("resolving home directory: %w", err)
	}

	targetDir := filepath.Join(homeDir, ".local", "bin")
	if err := os.MkdirAll(filepath.Clean(targetDir), 0o755); err != nil {
		slog.Warn("tools: installFromDir mkdir failed", "err", err)

		return fmt.Errorf("creating target directory: %w", err)
	}

	bin := filepath.Join(targetDir, tool)
	found, err := findArchiveToolBinary(dir, tool)
	if err != nil {
		return err
	}

	if found == "" {
		slog.Warn("tools: installFromDir binary not found", "tool", tool)

		return fmt.Errorf("binary %s not found in archive", tool)
	}

	return copyExecutable(found, bin)
}

func findArchiveToolBinary(dir string, tool string) (string, error) {
	found, err := findArchiveEntry(
		dir,
		func(_ string, entry os.DirEntry) (bool, error) {
			if entry.Name() != tool &&
				strings.TrimSuffix(entry.Name(), filepath.Ext(entry.Name())) != tool {
				return false, nil
			}

			info, err := entry.Info()
			if err != nil {
				slog.Warn("reading archive executable", "name", entry.Name(), "err", err)

				return false, fmt.Errorf("reading archive executable %s: %w", entry.Name(), err)
			}

			return info.Mode().IsRegular(), nil
		},
	)
	if err != nil || found != "" {
		return found, err
	}

	return findArchiveEntry(
		dir,
		func(path string, entry os.DirEntry) (bool, error) {
			return isPrefixedExecutableArchiveEntry(path, entry, tool)
		},
	)
}

func findArchiveEntry(dir string, matches func(string, os.DirEntry) (bool, error)) (string, error) {
	found := ""
	err := filepath.WalkDir(
		dir,
		func(path string, entry os.DirEntry, err error) error {
			if err != nil {
				slog.Warn("tools: findArchiveEntry walk failed", "err", err)

				return fmt.Errorf("walking archive directory: %w", err)
			}

			if entry.IsDir() {
				return nil
			}

			matched, matchErr := matches(path, entry)
			if matchErr != nil {
				return matchErr
			}

			if matched {
				found = path

				return filepath.SkipAll
			}

			return nil
		},
	)
	if err != nil {
		return found, fmt.Errorf("walking archive directory %s: %w", dir, err)
	}

	return found, nil
}

func isPrefixedExecutableArchiveEntry(path string, entry os.DirEntry, tool string) (bool, error) {
	if !strings.HasPrefix(entry.Name(), tool+"_") && !strings.HasPrefix(entry.Name(), tool+"-") {
		return false, nil
	}

	info, err := entry.Info()
	if err != nil {
		slog.Warn("tools: isPrefixedExecutableArchiveEntry info failed", "path", path, "err", err)

		return false, fmt.Errorf("reading archive entry %s: %w", path, err)
	}

	return info.Mode()&0o111 != 0, nil
}

func copyExecutable(src, dst string) error {
	cleanSrc := filepath.Clean(src)
	cleanDst := filepath.Clean(dst)
	slog.Info("tools: copyExecutable")
	payload, err := os.ReadFile(cleanSrc)
	if err != nil {
		slog.Warn("tools: copyExecutable read failed", "err", err)

		return fmt.Errorf("reading executable %s: %w", src, err)
	}

	dstRoot, err := os.OpenRoot(filepath.Dir(cleanDst))
	if err != nil {
		slog.Warn("tools: copyExecutable open destination dir failed", "err", err)

		return fmt.Errorf("opening destination directory for %s: %w", dst, err)
	}
	defer dstRoot.Close()

	baseName := filepath.Base(cleanDst)
	if err := dstRoot.WriteFile(baseName, payload, 0o600); err != nil {
		slog.Warn("tools: copyExecutable write failed", "err", err)

		return fmt.Errorf("writing executable %s: %w", dst, err)
	}

	if err := dstRoot.Chmod(baseName, 0o755); err != nil {
		slog.Warn("tools: copyExecutable chmod failed", "err", err)

		return fmt.Errorf("setting permissions on %s: %w", dst, err)
	}

	return nil
}

// DownloadToTempFile saves a download and returns its temporary path.
//
// Callers remove the file after installation.
//
// Example:
//
//	script, err := DownloadToTempFile(ctx, logger, url)
//	if err != nil {
//		return err
//	}
//	defer os.Remove(script)
func DownloadToTempFile(ctx context.Context, _ *telemetry.Logger, fileURL string) (string, error) {
	return downloadToTempFile(ctx, fileURL)
}

func downloadToTempFile(ctx context.Context, fileURL string) (string, error) {
	slog.InfoContext(ctx, "tools: downloadToTempFile")
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, fileURL, nil)
	if err != nil {
		slog.ErrorContext(ctx, "creating download request", "url", fileURL, "err", err)

		return "", fmt.Errorf("creating request for %s: %w", fileURL, err)
	}

	request.Header.Set("User-Agent", "dots")
	client := &http.Client{Timeout: 120 * time.Second}
	response, err := client.Do(request)
	if err != nil {
		return "", fmt.Errorf("executing download request for %s: %w", fileURL, err)
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		body, _ := io.ReadAll(response.Body)

		return "", fmt.Errorf(
			"download failed for %s: %d %s",
			fileURL,
			response.StatusCode,
			strings.TrimSpace(string(body)),
		)
	}

	tmp, err := os.CreateTemp("", "dots-*"+artifactSuffix(fileURL))
	if err != nil {
		return "", fmt.Errorf("creating temp file: %w", err)
	}

	defer func() {
		if err != nil {
			_ = os.Remove(tmp.Name())
		}
	}()
	_, err = io.Copy(tmp, response.Body)
	if err != nil {
		_ = tmp.Close()

		return "", fmt.Errorf("copying response body: %w", err)
	}

	if err := tmp.Close(); err != nil {
		return "", fmt.Errorf("closing temp file: %w", err)
	}

	if err := os.Chmod(tmp.Name(), 0o755); err != nil {
		return "", fmt.Errorf("setting permissions on temp file: %w", err)
	}

	return tmp.Name(), nil
}

func artifactSuffix(fileURL string) string {
	parsedURL, err := url.Parse(fileURL)
	if err != nil {
		return ""
	}

	name := path.Base(parsedURL.Path)

	for _, suffix := range []string{".tar.gz", ".tar.xz", ".deb", ".rpm", ".zip", ".gz"} {
		if strings.HasSuffix(name, suffix) {
			return suffix
		}
	}

	return ""
}

func runnerHasSudo() bool {
	return runner.HasCommand("sudo")
}
