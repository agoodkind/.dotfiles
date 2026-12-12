// Package debian implements Debian-family sync setup.
package debian

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"slices"
	"strings"
	"time"

	"goodkind.io/.dotfiles/internal/catalog"
	"goodkind.io/.dotfiles/internal/cmdexec"
	"goodkind.io/.dotfiles/internal/runner"
	"goodkind.io/.dotfiles/internal/sync/common"
	"goodkind.io/.dotfiles/internal/sync/platform"
	"goodkind.io/.dotfiles/internal/sync/platform/toolchain"
	"goodkind.io/.dotfiles/internal/telemetry"
)

const ppaReleaseProbeTimeout = 15 * time.Second

var (
	errMissingApt           = errors.New("install apt-get before syncing Debian packages")
	errMissingPackageConfig = errors.New("load the package catalog before syncing Debian packages")
)

type commandRunner interface {
	RunWithLogger(
		ctx context.Context,
		logger *telemetry.Logger,
		command string,
		args ...string,
	) error
	OutputWithLoggerAndEnv(
		ctx context.Context,
		logger *telemetry.Logger,
		env []string,
		command string,
		args ...string,
	) (string, error)
}

type commandLookup interface {
	HasCommand(name string) bool
}

type catalogProvider interface {
	PackageConfig() *catalog.PackageConfig
}

type privilegedRunner interface {
	Run(ctx context.Context, logger *telemetry.Logger, command string, args ...string) error
}

// ppaPublishChecker reports whether a launchpad PPA publishes packages for the
// running Ubuntu release. A freshly released Ubuntu (e.g. 26.04 "resolute")
// often runs weeks ahead of third-party PPAs, so adding a PPA that has no
// Release file for the current codename would poison every later apt-get with a
// 404. Probing first lets the bootstrap skip those PPAs cleanly.
type ppaPublishChecker interface {
	PublishesForCurrentRelease(ctx context.Context, ppa string) bool
}

type aptRepoBackend interface {
	HasRelease(ctx context.Context, baseURL, suite string) bool
	Download(ctx context.Context, fileURL string) ([]byte, error)
	Codename() string
}

// Deps holds the Debian installer dependencies.
type Deps struct {
	Commands   commandRunner
	Lookup     commandLookup
	Catalog    catalogProvider
	Privileged privilegedRunner
	PPAChecker ppaPublishChecker
	AptRepos   aptRepoBackend
}

// Installer applies Debian-family sync steps.
type Installer struct {
	deps      Deps
	toolchain *toolchain.Installer
}

// New builds a Debian installer from explicit dependencies.
func New(deps Deps, toolchainInstaller *toolchain.Installer) platform.Installer {
	return &Installer{
		deps:      deps,
		toolchain: toolchainInstaller,
	}
}

// NewRealDeps returns production dependencies for Debian setup.
func NewRealDeps() Deps {
	productionDeps := realDeps{}

	return Deps{
		Commands:   productionDeps,
		Lookup:     productionDeps,
		Catalog:    productionDeps,
		Privileged: productionDeps,
		PPAChecker: productionDeps,
		AptRepos:   productionDeps,
	}
}

// Name returns the display name for this installer.
func (installer *Installer) Name() string {
	return "Debian/Ubuntu/Proxmox"
}

// Supports reports whether this installer handles the provided host.
func (installer *Installer) Supports(host platform.Host) bool {
	if host.GOOS != platform.GOOSLinux {
		return false
	}

	return host.Distribution == platform.DistributionDebian ||
		host.Distribution == platform.DistributionUbuntu
}

// Install applies Debian-family sync setup.
func (installer *Installer) Install(ctx context.Context, request platform.Request) error {
	if request.SkipNetwork {
		return nil
	}

	installer.toolchain.EnsureBootstrapPathEntries()
	common.InfoContext(ctx, request.Logger, "  running Linux bootstrap")

	if err := common.EnsurePasswordlessSudo(ctx, request.Logger, "root"); err != nil {
		slog.WarnContext(ctx, "platform/debian: enable passwordless sudo", "err", err)
		common.WarnContext(
			ctx,
			request.Logger,
			"  failed to enable passwordless sudo; continuing without it",
		)
		_ = telemetry.Notify(
			"warn",
			"failed to enable passwordless sudo",
			common.SyncLogPath(),
			telemetry.RunID(ctx),
		)
	}

	var failures error

	for _, install := range []func() error{
		func() error { return installer.installDebianPackages(ctx, request) },
		func() error { return installer.installRustAndGit(ctx, request.Host, request.Logger) },
		func() error { return installer.toolchain.InstallGoToolsIfNeeded(ctx, request.Logger) },
	} {
		if err := install(); err != nil {
			if request.StrictMode {
				return err
			}

			failures = errors.Join(failures, err)
		}
	}

	return failures
}

// Git builds its Rust library with Cargo when the distribution Git is too old.
func (installer *Installer) installRustAndGit(
	ctx context.Context,
	host platform.Host,
	logger *telemetry.Logger,
) error {
	if err := installer.toolchain.InstallRustupIfNeeded(ctx, logger); err != nil {
		slog.WarnContext(ctx, "preparing Rust before Git", "err", err)

		return fmt.Errorf("prepare Rust before Git: %w", err)
	}

	return installer.ensureMinimumGitVersion(ctx, host, logger)
}

func (installer *Installer) installUbuntuPPAs(
	ctx context.Context,
	request platform.Request,
	cfg *catalog.PackageConfig,
) error {
	if request.Host.Distribution != platform.DistributionUbuntu || len(cfg.UbuntuPPAs) == 0 {
		return nil
	}

	logger := request.Logger
	if err := installer.deps.Privileged.Run(
		ctx,
		logger,
		"apt-get",
		"install",
		"-y",
		"-qq",
		"--no-upgrade",
		"software-properties-common",
	); err != nil {
		slog.WarnContext(ctx, "installing Ubuntu PPA prerequisites", "err", err)

		return fmt.Errorf("install software-properties-common for Ubuntu PPAs: %w", err)
	}

	var failures error
	added := false

	for _, ppa := range cfg.UbuntuPPAs {
		if installer.deps.PPAChecker != nil &&
			!installer.deps.PPAChecker.PublishesForCurrentRelease(ctx, ppa) {
			common.InfoContextf(
				ctx,
				logger,
				"  skipping PPA %s: no release published for this Ubuntu version",
				ppa,
			)

			continue
		}

		common.InfoContextf(ctx, logger, "  adding PPA %s", ppa)
		if err := installer.deps.Privileged.Run(
			ctx,
			logger,
			"add-apt-repository",
			"-y",
			ppa,
		); err != nil {
			failures = errors.Join(failures, fmt.Errorf("add PPA %s: %w", ppa, err))
			if request.StrictMode {
				return failures
			}

			continue
		}

		added = true
	}

	if added {
		if err := installer.deps.Privileged.Run(
			ctx,
			logger,
			"apt-get",
			"update",
			"-qq",
		); err != nil {
			slog.WarnContext(ctx, "refreshing apt metadata after adding PPAs", "err", err)

			return errors.Join(failures, fmt.Errorf("apt-get update after adding PPAs: %w", err))
		}
	}

	return failures
}

// ppaPublishesForCurrentRelease reports whether a launchpad PPA publishes a
// Release file for the running Ubuntu codename. It treats only an explicit
// not-found as unpublished; a missing codename or any transient probe error
// resolves to true so a flaky network never drops an otherwise-valid PPA.
func ppaPublishesForCurrentRelease(ctx context.Context, ppa string) bool {
	owner, name, ok := parsePPAOwnerName(ppa)
	if !ok {
		slog.DebugContext(
			ctx,
			"debian: PPA is not in ppa:owner/name form; adding without a release probe",
			"ppa",
			ppa,
		)

		return true
	}

	codename := ubuntuReleaseCodename()
	if codename == "" {
		slog.DebugContext(
			ctx,
			"debian: no Ubuntu codename found; adding PPA without a release probe",
			"ppa",
			ppa,
		)

		return true
	}

	releaseURL := fmt.Sprintf(
		"https://ppa.launchpadcontent.net/%s/%s/ubuntu/dists/%s/Release",
		owner,
		name,
		codename,
	)
	request, err := http.NewRequestWithContext(ctx, http.MethodHead, releaseURL, nil)
	if err != nil {
		slog.DebugContext(
			ctx,
			"debian: building PPA release probe failed; adding PPA anyway",
			"ppa",
			ppa,
			"err",
			err,
		)

		return true
	}

	client := &http.Client{Timeout: ppaReleaseProbeTimeout}
	response, err := client.Do(request)
	if err != nil {
		slog.DebugContext(
			ctx,
			"debian: PPA release probe request failed; adding PPA anyway",
			"ppa",
			ppa,
			"err",
			err,
		)

		return true
	}
	defer response.Body.Close()
	published := response.StatusCode != http.StatusNotFound &&
		response.StatusCode != http.StatusGone
	slog.DebugContext(
		ctx,
		"debian: probed PPA release",
		"ppa",
		ppa,
		"codename",
		codename,
		"status",
		response.StatusCode,
		"published",
		published,
	)

	return published
}

// parsePPAOwnerName splits a "ppa:owner/name" reference into its owner and name.
func parsePPAOwnerName(ppa string) (string, string, bool) {
	trimmed := strings.TrimPrefix(ppa, "ppa:")
	owner, name, found := strings.Cut(trimmed, "/")
	if !found || owner == "" || name == "" {
		return "", "", false
	}

	return owner, name, true
}

// ubuntuReleaseCodename reads VERSION_CODENAME from /etc/os-release (e.g. "noble"
// for 24.04, "resolute" for 26.04), returning "" when it cannot be determined.
func ubuntuReleaseCodename() string {
	data, err := os.ReadFile("/etc/os-release")
	if err != nil {
		slog.Debug("debian: reading /etc/os-release failed", "err", err)
		return ""
	}

	for line := range strings.SplitSeq(string(data), "\n") {
		value, ok := strings.CutPrefix(line, "VERSION_CODENAME=")
		if !ok {
			continue
		}

		return strings.Trim(strings.TrimSpace(value), `"`)
	}

	return ""
}

func (installer *Installer) installDebianPackages(
	ctx context.Context,
	request platform.Request,
) error {
	cfg := installer.deps.Catalog.PackageConfig()
	if cfg == nil {
		return errMissingPackageConfig
	}

	failures := installer.installAptPackages(ctx, request, cfg)
	if failures != nil && request.StrictMode {
		return failures
	}

	if !installer.deps.Lookup.HasCommand("snap") {
		return failures
	}

	for _, pkg := range cfg.SnapPackages {
		target := snapPackageName(pkg)
		if target == "" {
			continue
		}

		if err := installer.installSnapPackage(ctx, target, request.Logger); err != nil {
			failures = errors.Join(failures, fmt.Errorf("install snap %s: %w", target, err))
			if request.StrictMode {
				return failures
			}
		}
	}

	return failures
}

const dpkgInventoryFormat = "-f=${Package}\\t${db:Status-Status}\\n"

func (installer *Installer) missingAptPackages(
	ctx context.Context,
	cfg *catalog.PackageConfig,
) ([]string, error) {
	output, err := installer.deps.Commands.OutputWithLoggerAndEnv(
		ctx,
		nil,
		nil,
		"dpkg-query",
		"-W",
		dpkgInventoryFormat,
	)
	if err != nil {
		slog.WarnContext(ctx, "reading installed Debian packages", "err", err)

		return nil, fmt.Errorf("list installed Debian packages: %w", err)
	}

	seen := make(map[string]bool)

	for line := range strings.SplitSeq(output, "\n") {
		name, status, ok := strings.Cut(line, "\t")
		if ok && status == "installed" {
			seen[name] = true
		}
	}

	var missing []string

	for _, item := range slices.Concat(cfg.CommonPackages, cfg.AptSpecific) {
		if isSnapPackage(item, cfg.SnapPackages) {
			continue
		}

		for mapped := range strings.FieldsSeq(aptPackageName(item)) {
			if !seen[mapped] {
				missing = append(missing, mapped)
				seen[mapped] = true
			}
		}
	}

	return missing, nil
}

func (installer *Installer) installAptPackages(
	ctx context.Context,
	request platform.Request,
	cfg *catalog.PackageConfig,
) error {
	if !installer.deps.Lookup.HasCommand("apt-get") {
		return errMissingApt
	}

	missing, err := installer.missingAptPackages(ctx, cfg)
	if err != nil {
		return err
	}

	upgrade := request.Extensive && request.Host.Distribution == platform.DistributionUbuntu
	if len(missing) == 0 && !upgrade {
		return nil
	}

	if err := installer.deps.Privileged.Run(
		ctx,
		request.Logger,
		"apt-get",
		"update",
		"-qq",
	); err != nil {
		slog.WarnContext(ctx, "refreshing apt metadata", "err", err)

		return fmt.Errorf("running apt-get update: %w", err)
	}

	var failures error
	if len(missing) > 0 {
		failures = installer.installAptCatalog(ctx, request, cfg, missing)
		if request.StrictMode && failures != nil {
			return failures
		}
	}

	if upgrade {
		failures = errors.Join(failures, installer.upgradeUbuntuPackages(ctx, request.Logger))
	}

	return failures
}

func (installer *Installer) installAptCatalog(
	ctx context.Context,
	request platform.Request,
	cfg *catalog.PackageConfig,
	missing []string,
) error {
	failures := installer.installUbuntuPPAs(ctx, request, cfg)
	if failures != nil && request.StrictMode {
		return failures
	}

	ooklaReady, repoErr := installer.installAptRepos(ctx, request, cfg)
	if repoErr != nil && request.StrictMode {
		return repoErr
	}

	installErr := installer.installMissingAptPackages(ctx, request.Logger, missing, ooklaReady)

	failures = errors.Join(failures, repoErr, installErr)
	if failures != nil {
		slog.WarnContext(ctx, "installing packages from the apt catalog", "err", failures)
	}

	return failures
}

func (installer *Installer) installMissingAptPackages(
	ctx context.Context,
	logger *telemetry.Logger,
	missing []string,
	ooklaReady bool,
) error {
	if slices.Contains(missing, officialSpeedtestPackage) {
		if !ooklaReady {
			common.InfoContext(ctx, logger, "  skipping speedtest: Ookla apt repo is unavailable")
			missing = slices.DeleteFunc(
				missing,
				func(pkg string) bool { return pkg == officialSpeedtestPackage },
			)
		} else if err := installer.deps.Privileged.Run(
			ctx,
			logger,
			"apt-get",
			"remove",
			"-y",
			"-qq",
			unofficialSpeedtestCLIPackage,
		); err != nil {
			slog.WarnContext(ctx, "removing conflicting speedtest-cli", "err", err)

			return fmt.Errorf("remove conflicting speedtest-cli: %w", err)
		}
	}

	if len(missing) == 0 {
		return nil
	}

	args := append([]string{aptCommandInstall, "-y", "-qq", "--no-upgrade"}, missing...)
	if err := installer.deps.Privileged.Run(ctx, logger, "apt-get", args...); err != nil {
		slog.WarnContext(ctx, "installing missing apt packages", "err", err)

		return fmt.Errorf("running apt-get install: %w", err)
	}

	return nil
}

func (installer *Installer) upgradeUbuntuPackages(
	ctx context.Context,
	logger *telemetry.Logger,
) error {
	if err := installer.deps.Privileged.Run(
		ctx,
		logger,
		"env",
		"DEBIAN_FRONTEND=noninteractive",
		"apt-get",
		"-y",
		"-o",
		"Dpkg::Options::=--force-confdef",
		"-o",
		"Dpkg::Options::=--force-confold",
		"dist-upgrade",
	); err != nil {
		slog.WarnContext(ctx, "upgrading Ubuntu packages", "err", err)

		return fmt.Errorf("running apt-get dist-upgrade: %w", err)
	}

	if err := installer.deps.Privileged.Run(
		ctx,
		logger,
		"apt-get",
		"-y",
		"autoremove",
	); err != nil {
		slog.WarnContext(ctx, "removing unused Ubuntu packages", "err", err)

		return fmt.Errorf("running apt-get autoremove: %w", err)
	}

	return nil
}

func (installer *Installer) installSnapPackage(
	ctx context.Context,
	packageName string,
	logger *telemetry.Logger,
) error {
	if installer.deps.Commands.RunWithLogger(ctx, logger, "snap", "list", packageName) == nil {
		return nil
	}

	args := []string{"install", packageName}
	if installer.isSnapClassic(ctx, packageName) {
		args = []string{"install", "--classic", packageName}
	}

	if err := installer.deps.Privileged.Run(ctx, logger, "snap", args...); err != nil {
		if installer.isSnapClassic(ctx, packageName) {
			slog.WarnContext(ctx, "running snap install", "err", err)
			return fmt.Errorf("running snap install: %w", err)
		}

		if installer.deps.Commands.RunWithLogger(ctx, logger, "snap", "info", packageName) != nil {
			slog.WarnContext(ctx, "running snap install", "err", err)
			return fmt.Errorf("running snap install: %w", err)
		}

		if err := installer.deps.Privileged.Run(
			ctx,
			logger,
			"snap",
			"install",
			"--classic",
			packageName,
		); err != nil {
			slog.WarnContext(ctx, "running snap install", "err", err)
			return fmt.Errorf("running snap install: %w", err)
		}
	}

	return nil
}

func (installer *Installer) isSnapClassic(ctx context.Context, packageName string) bool {
	output, err := installer.deps.Commands.OutputWithLoggerAndEnv(
		ctx,
		nil,
		nil,
		"snap",
		"info",
		packageName,
	)
	if err != nil {
		return false
	}

	return strings.Contains(output, "classic") && strings.Contains(output, "confinement")
}

type toolName string

const (
	toolAck     toolName = "ack"
	toolFd      toolName = "fd"
	toolRg      toolName = "rg"
	toolOpenssh toolName = "openssh"
)

func aptPackageName(packageName string) string {
	switch toolName(packageName) {
	case toolAck:
		return "ack-grep"
	case toolFd:
		return "fd-find"
	case toolRg:
		return "ripgrep"
	case toolOpenssh:
		return "openssh-client openssh-server"
	}

	return packageName
}

func isSnapPackage(packageName string, snapList []string) bool {
	return slices.Contains(snapList, packageName)
}

func snapPackageName(packageName string) string {
	if packageName == "neovim" {
		return "nvim"
	}

	return packageName
}

type realDeps struct{}

func (realDeps) RunWithLogger(
	ctx context.Context,
	logger *telemetry.Logger,
	command string,
	args ...string,
) error {
	if err := cmdexec.RunWithLogger(ctx, logger, command, args...); err != nil {
		slog.WarnContext(ctx, "platform/debian: run command", "command", command, "err", err)
		return fmt.Errorf("run %s: %w", command, err)
	}

	return nil
}

func (realDeps) OutputWithLoggerAndEnv(
	ctx context.Context,
	logger *telemetry.Logger,
	env []string,
	command string,
	args ...string,
) (string, error) {
	output, err := cmdexec.OutputWithLoggerAndEnv(ctx, logger, env, command, args...)
	if err != nil {
		slog.WarnContext(ctx, "platform/debian: output command", "command", command, "err", err)
		return output, fmt.Errorf("output %s: %w", command, err)
	}

	return output, nil
}

func (realDeps) HasCommand(name string) bool {
	return runner.HasCommand(name)
}

func (realDeps) PackageConfig() *catalog.PackageConfig {
	return catalog.DefaultPackageConfig()
}

func (realDeps) Run(
	ctx context.Context,
	logger *telemetry.Logger,
	command string,
	args ...string,
) error {
	if err := common.RunDebianPrivilegedCommand(ctx, logger, command, args...); err != nil {
		slog.WarnContext(
			ctx,
			"platform/debian: run privileged command",
			"command",
			command,
			"err",
			err,
		)

		return fmt.Errorf("run privileged %s: %w", command, err)
	}

	return nil
}

func (realDeps) PublishesForCurrentRelease(ctx context.Context, ppa string) bool {
	return ppaPublishesForCurrentRelease(ctx, ppa)
}

func (realDeps) HasRelease(ctx context.Context, baseURL, suite string) bool {
	return aptRepoPublishesRelease(ctx, baseURL, suite)
}

func (realDeps) Download(ctx context.Context, fileURL string) ([]byte, error) {
	return downloadAptRepoFile(ctx, fileURL)
}

func (realDeps) Codename() string {
	return ubuntuReleaseCodename()
}
