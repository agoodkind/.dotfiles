package debian

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"goodkind.io/.dotfiles/internal/sync/common"
	"goodkind.io/.dotfiles/internal/sync/platform"
	"goodkind.io/.dotfiles/internal/telemetry"
)

const (
	aptCommandInstall          = "install"
	minimumGitMajor            = 2
	minimumGitMinor            = 54
	gitSourceVersion           = "2.56.1"
	gitSourceTarballURL        = "https://www.kernel.org/pub/software/scm/git/git-2.56.1.tar.xz"
	gitSourceTarballSHA256     = "f0b0bf89264b9bd2e1c640363e7529643989da76281600473c50745cd34a607f"
	gitSourceInstallPrefix     = "/usr/local"
	gitSourceDownloadTimeout   = 5 * time.Minute
	gitSourceTarballByteLimit  = 64 << 20
	debianBackportsSourcesPath = "/etc/apt/sources.list.d/debian-backports.sources"
	debianArchiveMirrorURL     = "http://deb.debian.org/debian"
	debianArchiveKeyringPath   = "/usr/share/keyrings/debian-archive-keyring.gpg"
)

var (
	errMissingDebianCodename = errors.New("cannot determine Debian release codename for backports")
	errGitTarballStatus      = errors.New("unexpected HTTP status downloading git tarball")
	errGitTarballChecksum    = errors.New("git source tarball checksum mismatch")
	errGitVersionTooOld      = errors.New("installed git is still older than 2.54")
)

func (installer *Installer) ensureMinimumGitVersion(
	ctx context.Context,
	host platform.Host,
	logger *telemetry.Logger,
) error {
	if !installer.deps.Lookup.HasCommand("apt-get") {
		return nil
	}

	if installer.currentGitMeetsMinimum(ctx, logger) {
		return nil
	}

	if host.Distribution == platform.DistributionDebian {
		if err := installer.installDebianBackportsGit(ctx, logger); err != nil {
			slog.WarnContext(ctx, "debian: installing backports git", "err", err)
			common.WarnContext(
				ctx,
				logger,
				"  failed to install Debian backports git; falling back to source build",
			)
		} else if installer.currentGitMeetsMinimum(ctx, logger) {
			return nil
		}
	}

	if err := installer.installGitFromSource(
		ctx,
		logger,
		gitSourceTarballURL,
		gitSourceTarballSHA256,
	); err != nil {
		return err
	}

	if !installer.currentGitMeetsMinimum(ctx, logger) {
		return errGitVersionTooOld
	}

	return nil
}

func (installer *Installer) currentGitMeetsMinimum(
	ctx context.Context,
	logger *telemetry.Logger,
) bool {
	output, err := installer.deps.Commands.OutputWithLoggerAndEnv(
		ctx,
		logger,
		nil,
		"git",
		"--version",
	)
	if err != nil {
		return false
	}

	return gitVersionMeetsMinimum(output)
}

func gitVersionMeetsMinimum(versionOutput string) bool {
	trimmed := strings.TrimSpace(versionOutput)
	version, _ := strings.CutPrefix(trimmed, "git version ")
	majorText, rest, hasMinor := strings.Cut(version, ".")
	if !hasMinor {
		return false
	}

	minorText, _, _ := strings.Cut(rest, ".")
	major, majorErr := strconv.Atoi(majorText)
	minor, minorErr := strconv.Atoi(minorText)
	if majorErr != nil || minorErr != nil {
		return false
	}

	return major > minimumGitMajor || (major == minimumGitMajor && minor >= minimumGitMinor)
}

func (installer *Installer) installDebianBackportsGit(
	ctx context.Context,
	logger *telemetry.Logger,
) error {
	codename := installer.aptRepoCodename()
	if codename == "" {
		slog.WarnContext(ctx, "debian: missing release codename for backports")

		return errMissingDebianCodename
	}

	backportsSuite := codename + "-backports"
	sourcesContent := fmt.Sprintf(
		"Types: deb\nURIs: %s\nSuites: %s\nComponents: main\nSigned-By: %s\n",
		debianArchiveMirrorURL,
		backportsSuite,
		debianArchiveKeyringPath,
	)
	if err := installer.installPrivilegedFile(
		ctx,
		logger,
		"dotfiles-debian-backports-*",
		sourcesContent,
		debianBackportsSourcesPath,
	); err != nil {
		slog.WarnContext(
			ctx,
			"debian: writing backports sources",
			"suite",
			backportsSuite,
			"err",
			err,
		)

		return fmt.Errorf("write Debian backports sources: %w", err)
	}

	if err := installer.deps.Privileged.Run(ctx, logger, "apt-get", "update", "-qq"); err != nil {
		slog.WarnContext(
			ctx,
			"debian: apt-get update for backports",
			"suite",
			backportsSuite,
			"err",
			err,
		)

		return fmt.Errorf("apt-get update after enabling %s: %w", backportsSuite, err)
	}

	common.InfoContextf(ctx, logger, "  installing git from %s", backportsSuite)

	if err := installer.deps.Privileged.Run(
		ctx,
		logger,
		"apt-get",
		aptCommandInstall,
		"-y",
		"-qq",
		"-t",
		backportsSuite,
		"git",
	); err != nil {
		slog.WarnContext(
			ctx,
			"debian: installing backports git package",
			"suite",
			backportsSuite,
			"err",
			err,
		)

		return fmt.Errorf("install git from %s: %w", backportsSuite, err)
	}

	return nil
}

func (installer *Installer) installPrivilegedFile(
	ctx context.Context,
	logger *telemetry.Logger,
	tempPattern string,
	content string,
	destPath string,
) error {
	slog.DebugContext(ctx, "debian: installing privileged file", "dest", destPath)

	tempFile, err := os.CreateTemp("", tempPattern)
	if err != nil {
		slog.WarnContext(ctx, "debian: creating temp file", "dest", destPath, "err", err)

		return fmt.Errorf("create temp file: %w", err)
	}

	tempPath := tempFile.Name()
	defer os.Remove(tempPath)

	if _, err := tempFile.WriteString(content); err != nil {
		_ = tempFile.Close()
		slog.WarnContext(ctx, "debian: writing temp file", "dest", destPath, "err", err)

		return fmt.Errorf("write temp file: %w", err)
	}

	if err := tempFile.Close(); err != nil {
		slog.WarnContext(ctx, "debian: closing temp file", "dest", destPath, "err", err)

		return fmt.Errorf("close temp file: %w", err)
	}

	if err := installer.deps.Privileged.Run(
		ctx,
		logger,
		aptCommandInstall,
		"-m",
		"0644",
		tempPath,
		destPath,
	); err != nil {
		slog.WarnContext(ctx, "debian: installing privileged file", "dest", destPath, "err", err)

		return fmt.Errorf("install %s: %w", destPath, err)
	}

	return nil
}

func (installer *Installer) installGitFromSource(
	ctx context.Context,
	logger *telemetry.Logger,
	tarballURL string,
	expectedSHA256 string,
) error {
	for _, command := range []string{"cargo", "rustc"} {
		if err := installer.deps.Commands.RunWithLogger(
			ctx,
			logger,
			command,
			"--version",
		); err != nil {
			slog.WarnContext(ctx, "checking Git build prerequisite", "command", command, "err", err)

			return fmt.Errorf(
				"building Git %s requires a working %s: %w",
				gitSourceVersion,
				command,
				err,
			)
		}
	}

	common.InfoContextf(
		ctx,
		logger,
		"  building git %s from source into %s",
		gitSourceVersion,
		gitSourceInstallPrefix,
	)

	buildDeps := []string{
		aptCommandInstall,
		"-y",
		"-qq",
		"build-essential",
		"libcurl4-openssl-dev",
		"libexpat1-dev",
		"gettext",
		"libz-dev",
		"libssl-dev",
		"xz-utils",
	}
	if err := installer.deps.Privileged.Run(ctx, logger, "apt-get", buildDeps...); err != nil {
		slog.WarnContext(ctx, "debian: installing git build dependencies", "err", err)

		return fmt.Errorf("install git build dependencies: %w", err)
	}

	buildDir, err := os.MkdirTemp("", "dotfiles-git-build-*")
	if err != nil {
		slog.WarnContext(ctx, "debian: creating git build directory", "err", err)

		return fmt.Errorf("create git build directory: %w", err)
	}
	defer os.RemoveAll(buildDir)

	tarballPath := filepath.Join(buildDir, "git-"+gitSourceVersion+".tar.xz")
	if err := downloadAndVerifyTarball(ctx, tarballURL, expectedSHA256, tarballPath); err != nil {
		return err
	}

	if err := installer.deps.Commands.RunWithLogger(
		ctx,
		logger,
		"tar",
		"-xJf",
		tarballPath,
		"-C",
		buildDir,
	); err != nil {
		slog.WarnContext(ctx, "debian: extracting git tarball", "err", err)

		return fmt.Errorf("extract git tarball: %w", err)
	}

	sourceDir := filepath.Join(buildDir, "git-"+gitSourceVersion)

	return installer.compileAndInstallGitSource(ctx, logger, sourceDir)
}

func (installer *Installer) compileAndInstallGitSource(
	ctx context.Context,
	logger *telemetry.Logger,
	sourceDir string,
) error {
	jobsArg := "-j" + strconv.Itoa(max(runtime.NumCPU(), 1))
	prefixArg := "prefix=" + gitSourceInstallPrefix
	staging := filepath.Join(filepath.Dir(sourceDir), "install")

	// Run the install target with the same Cargo environment as the build.
	if err := installer.deps.Commands.RunWithLogger(
		ctx,
		logger,
		"make",
		"-C",
		sourceDir,
		prefixArg,
		"NO_TCLTK=1",
		"NO_GETTEXT=1",
		jobsArg,
		"DESTDIR="+staging,
		"install",
	); err != nil {
		slog.WarnContext(
			ctx,
			"debian: compiling git from source",
			"version",
			gitSourceVersion,
			"err",
			err,
		)

		return fmt.Errorf("compile git %s: %w", gitSourceVersion, err)
	}

	if err := installer.deps.Privileged.Run(
		ctx,
		logger,
		"cp",
		"--recursive",
		"--preserve=links",
		"--remove-destination",
		filepath.Join(staging, gitSourceInstallPrefix)+"/.",
		gitSourceInstallPrefix,
	); err != nil {
		slog.WarnContext(
			ctx,
			"debian: installing git from source",
			"version",
			gitSourceVersion,
			"err",
			err,
		)

		return fmt.Errorf("install git %s: %w", gitSourceVersion, err)
	}

	return nil
}

func downloadAndVerifyTarball(
	ctx context.Context,
	fileURL string,
	expectedSHA256 string,
	destPath string,
) error {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, fileURL, nil)
	if err != nil {
		slog.WarnContext(ctx, "debian: building git tarball request", "url", fileURL, "err", err)

		return fmt.Errorf("build download request for %s: %w", fileURL, err)
	}

	httpClient := &http.Client{
		Transport:     nil,
		CheckRedirect: nil,
		Jar:           nil,
		Timeout:       gitSourceDownloadTimeout,
	}
	response, err := httpClient.Do(request)
	if err != nil {
		slog.WarnContext(ctx, "debian: downloading git tarball", "url", fileURL, "err", err)

		return fmt.Errorf("download %s: %w", fileURL, err)
	}
	defer response.Body.Close()

	if response.StatusCode < http.StatusOK || response.StatusCode >= http.StatusMultipleChoices {
		slog.WarnContext(
			ctx,
			"debian: git tarball download returned non-2xx",
			"url",
			fileURL,
			"status",
			response.StatusCode,
		)

		return fmt.Errorf("%w: %s returned %d", errGitTarballStatus, fileURL, response.StatusCode)
	}

	outFile, err := os.Create(filepath.Clean(destPath))
	if err != nil {
		slog.WarnContext(
			ctx,
			"debian: creating git tarball destination",
			"path",
			destPath,
			"err",
			err,
		)

		return fmt.Errorf("create tarball destination: %w", err)
	}

	hasher := sha256.New()
	_, copyErr := io.Copy(
		io.MultiWriter(outFile, hasher),
		io.LimitReader(response.Body, gitSourceTarballByteLimit),
	)
	closeErr := outFile.Close()
	if copyErr != nil {
		slog.WarnContext(ctx, "debian: writing git tarball", "url", fileURL, "err", copyErr)

		return fmt.Errorf("write tarball %s: %w", fileURL, copyErr)
	}

	if closeErr != nil {
		slog.WarnContext(ctx, "debian: closing git tarball", "path", destPath, "err", closeErr)

		return fmt.Errorf("close tarball %s: %w", destPath, closeErr)
	}

	actualSHA256 := hex.EncodeToString(hasher.Sum(nil))
	if actualSHA256 != expectedSHA256 {
		slog.WarnContext(
			ctx,
			"debian: git tarball checksum mismatch",
			"got",
			actualSHA256,
			"want",
			expectedSHA256,
		)

		return fmt.Errorf(
			"%w: got %s, want %s",
			errGitTarballChecksum,
			actualSHA256,
			expectedSHA256,
		)
	}

	return nil
}
