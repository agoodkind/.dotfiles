// Package macos implements macOS-specific sync setup.
package macos

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"goodkind.io/.dotfiles/internal/catalog"
	"goodkind.io/.dotfiles/internal/cmdexec"
	"goodkind.io/.dotfiles/internal/homebrew"
	"goodkind.io/.dotfiles/internal/runner"
	"goodkind.io/.dotfiles/internal/sync/common"
	"goodkind.io/.dotfiles/internal/sync/platform"
	"goodkind.io/.dotfiles/internal/sync/platform/toolchain"
	"goodkind.io/.dotfiles/internal/sync/tools"
	"goodkind.io/.dotfiles/internal/telemetry"
	"goodkind.io/.dotfiles/internal/util"
)

var (
	errMissingHomebrew      = errors.New("install Homebrew before syncing macOS packages")
	errMissingPackageConfig = errors.New("load the package catalog before syncing macOS packages")
	errMissingCaskPin       = errors.New("brew did not pin the cask")
)

type commandRunner interface {
	Capture(ctx context.Context, command string, args ...string) (string, string, error)
	RunWithLogger(
		ctx context.Context,
		logger *telemetry.Logger,
		command string,
		args ...string,
	) error
	CommandSucceeds(ctx context.Context, command string, args ...string) bool
	Output(ctx context.Context, command string, args ...string) (string, error)
}

type commandLookup interface {
	HasCommand(name string) bool
}

type downloader interface {
	DownloadToTempFile(
		ctx context.Context,
		logger *telemetry.Logger,
		fileURL string,
	) (string, error)
}

type fileSystem interface {
	MkdirAll(path string, perm os.FileMode) error
	PathExists(path string) bool
	ReadFile(path string) ([]byte, error)
	Remove(path string) error
}

type environment interface {
	Getenv(key string) string
}

type catalogProvider interface {
	MacConfig() *catalog.MacConfig
	MacPatchConfig() *catalog.MacPatchConfig
	PackageConfig() *catalog.PackageConfig
}

type pathResolver interface {
	ResolveConfigPath(value string, dotfiles string) string
}

type sudoChecker interface {
	HasSudoAccess(ctx context.Context, logger *telemetry.Logger) bool
}

// Deps holds the macOS installer dependencies.
type Deps struct {
	Commands commandRunner
	Lookup   commandLookup
	Download downloader
	Files    fileSystem
	Env      environment
	Catalog  catalogProvider
	Paths    pathResolver
	Sudo     sudoChecker
}

// Installer applies macOS-specific sync steps.
type Installer struct {
	deps      Deps
	toolchain *toolchain.Installer
}

// New builds a macOS installer from explicit dependencies.
func New(deps Deps, toolchainInstaller *toolchain.Installer) platform.Installer {
	return &Installer{
		deps:      deps,
		toolchain: toolchainInstaller,
	}
}

// NewRealDeps returns production dependencies for macOS setup.
func NewRealDeps() Deps {
	productionDeps := realDeps{}

	return Deps{
		Commands: productionDeps,
		Lookup:   productionDeps,
		Download: productionDeps,
		Files:    productionDeps,
		Env:      productionDeps,
		Catalog:  productionDeps,
		Paths:    productionDeps,
		Sudo:     productionDeps,
	}
}

// Name returns the display name for this installer.
func (installer *Installer) Name() string {
	return "macOS"
}

// Supports reports whether this installer handles the provided host.
func (installer *Installer) Supports(host platform.Host) bool {
	return host.GOOS == platform.GOOSDarwin
}

// Install applies macOS-specific sync setup.
func (installer *Installer) Install(ctx context.Context, request platform.Request) error {
	if request.SkipNetwork {
		return nil
	}

	installer.toolchain.EnsureBootstrapPathEntries()
	common.InfoContext(ctx, request.Logger, "  running macOS bootstrap")

	if err := common.EnsurePasswordlessSudo(ctx, request.Logger, "wheel"); err != nil {
		slog.WarnContext(ctx, "platform/macos: enable passwordless sudo", "err", err)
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

	if err := installer.ensureHomebrewInstalled(ctx, request.Logger); err != nil {
		return err
	}

	var failures error

	for _, install := range []func() error{
		func() error { return installer.runMacDefaults(ctx, request.Logger) },
		func() error { return installer.installMacPackages(ctx, request) },
		func() error { return installer.toolchain.InstallRustupIfNeeded(ctx, request.Logger) },
		func() error { return installer.installTouchIDHelper(ctx, request.Logger) },
		func() error { return installer.ensureMacPatchIfNeeded(ctx, request.Logger) },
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

func (installer *Installer) ensureHomebrewInstalled(
	ctx context.Context,
	logger *telemetry.Logger,
) error {
	slog.InfoContext(ctx, "platform/macos: ensureHomebrewInstalled")
	if installer.deps.Lookup.HasCommand("brew") {
		return nil
	}

	scriptPath, err := installer.deps.Download.DownloadToTempFile(
		ctx,
		logger,
		"https://raw.githubusercontent.com/Homebrew/install/HEAD/install.sh",
	)
	if err != nil {
		slog.WarnContext(ctx, "downloading tool", "err", err)
		return fmt.Errorf("downloading tool: %w", err)
	}
	defer installer.deps.Files.Remove(scriptPath)

	if err := installer.deps.Commands.RunWithLogger(ctx, logger, "bash", scriptPath); err != nil {
		slog.WarnContext(ctx, "running bash", "err", err)
		return fmt.Errorf("running bash: %w", err)
	}

	return nil
}

const (
	defaultsCommand = "defaults"
	boolFlag        = "-bool"
	stringFlag      = "-string"
	enabled         = "true"
	finderService   = "Finder"
	finderDomain    = "com.apple.finder"
	dockDomain      = "com.apple.dock"
	desktopDomain   = "com.apple.desktopservices"
)

type preference struct {
	domain  string
	key     string
	flag    string
	value   string
	service string
}

func (installer *Installer) runMacDefaults(ctx context.Context, logger *telemetry.Logger) error {
	settings := []preference{
		{finderDomain, "AppleShowAllFiles", boolFlag, enabled, finderService},
		{finderDomain, "ShowPathbar", boolFlag, enabled, finderService},
		{finderDomain, "ShowStatusBar", boolFlag, enabled, finderService},
		{"NSGlobalDomain", "AppleShowAllExtensions", boolFlag, enabled, finderService},
		{desktopDomain, "DSDontWriteNetworkStores", boolFlag, enabled, finderService},
		{desktopDomain, "DSDontWriteUSBStores", boolFlag, enabled, finderService},
		{dockDomain, "mouse-over-hilite-stack", boolFlag, enabled, "Dock"},
		{dockDomain, "mineffect", stringFlag, "suck", "Dock"},
		{"com.google.Chrome", "BuiltInDnsClientEnabled", boolFlag, "false", ""},
	}

	if path := installer.deps.Catalog.MacConfig().ScreenshotDir; path != "" {
		dir := os.Expand(path, installer.deps.Env.Getenv)
		if !installer.deps.Files.PathExists(dir) {
			if err := installer.deps.Files.MkdirAll(filepath.Clean(dir), 0o755); err != nil {
				slog.WarnContext(ctx, "creating screenshot directory", "err", err)

				return fmt.Errorf("create screenshot directory: %w", err)
			}
		}

		settings = append(
			settings,
			preference{
				"com.apple.screencapture",
				"location",
				stringFlag,
				dir,
				"SystemUIServer",
			},
		)
	}

	restart := make(map[string]bool)

	for _, setting := range settings {
		matches, err := installer.preferenceMatches(ctx, setting)
		if err != nil {
			return err
		}

		if matches {
			continue
		}

		if err := installer.deps.Commands.RunWithLogger(
			ctx,
			logger,
			defaultsCommand,
			"write",
			setting.domain,
			setting.key,
			setting.flag,
			setting.value,
		); err != nil {
			slog.WarnContext(ctx, "writing macOS preference", "key", setting.key, "err", err)

			return fmt.Errorf("write %s %s: %w", setting.domain, setting.key, err)
		}

		if setting.service != "" {
			restart[setting.service] = true
		}
	}

	for _, service := range slices.Sorted(maps.Keys(restart)) {
		if err := installer.deps.Commands.RunWithLogger(
			ctx,
			logger,
			"killall",
			service,
		); err != nil {
			slog.WarnContext(ctx, "refreshing macOS service", "service", service, "err", err)
		}
	}

	return nil
}

func missingPreference(err error) bool {
	var exit *exec.ExitError
	if !errors.As(err, &exit) {
		return false
	}

	detail := string(exit.Stderr)

	return strings.Contains(detail, "does not exist") ||
		strings.Contains(detail, "Could not find key") ||
		strings.Contains(detail, "not found")
}

func (installer *Installer) preferenceMatches(
	ctx context.Context,
	setting preference,
) (bool, error) {
	kind, err := installer.deps.Commands.Output(
		ctx,
		defaultsCommand,
		"read-type",
		setting.domain,
		setting.key,
	)
	if err != nil {
		if missingPreference(err) {
			return false, nil
		}

		slog.WarnContext(ctx, "reading macOS preference type", "key", setting.key, "err", err)

		return false, fmt.Errorf("read type of %s %s: %w", setting.domain, setting.key, err)
	}

	wantType := "Type is string"
	if setting.flag == boolFlag {
		wantType = "Type is boolean"
	}

	if strings.TrimSpace(kind) != wantType {
		return false, nil
	}

	output, err := installer.deps.Commands.Output(
		ctx,
		defaultsCommand,
		"read",
		setting.domain,
		setting.key,
	)
	if err != nil {
		slog.WarnContext(ctx, "reading macOS preference", "key", setting.key, "err", err)

		return false, fmt.Errorf("read %s %s: %w", setting.domain, setting.key, err)
	}

	if setting.flag == boolFlag {
		value, parseErr := strconv.ParseBool(strings.TrimSpace(output))

		return parseErr == nil && strconv.FormatBool(value) == setting.value, nil
	}

	return strings.TrimSuffix(output, "\n") == setting.value, nil
}

func (installer *Installer) touchIDConfigured() (bool, error) {
	const minFields = 3

	for _, path := range []string{"/etc/pam.d/sudo_local", "/etc/pam.d/sudo"} {
		content, err := installer.deps.Files.ReadFile(path)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}

		if err != nil {
			slog.Warn("checking sudo authentication configuration", "path", path, "err", err)

			return false, fmt.Errorf("read sudo authentication rules in %s: %w", path, err)
		}

		for line := range strings.SplitSeq(string(content), "\n") {
			fields := strings.Fields(line)
			if len(fields) >= minFields && fields[0] == "auth" &&
				filepath.Base(fields[2]) == "pam_tid.so" {
				return true, nil
			}
		}
	}

	return false, nil
}

func (installer *Installer) installTouchIDHelper(
	ctx context.Context,
	logger *telemetry.Logger,
) error {
	configured, err := installer.touchIDConfigured()
	if err != nil {
		return err
	}

	if configured {
		return nil
	}

	slog.InfoContext(ctx, "platform/macos: installTouchIDHelper")
	scriptPath, err := installer.deps.Download.DownloadToTempFile(
		ctx,
		logger,
		"https://git.io/sudo-touch-id",
	)
	if err != nil {
		slog.WarnContext(ctx, "downloading tool", "err", err)
		return fmt.Errorf("downloading tool: %w", err)
	}
	defer installer.deps.Files.Remove(scriptPath)

	if err := installer.deps.Commands.RunWithLogger(ctx, logger, "sh", scriptPath); err != nil {
		slog.WarnContext(ctx, "running sh", "err", err)
		return fmt.Errorf("running sh: %w", err)
	}

	return nil
}

func (installer *Installer) ensureMacPatchIfNeeded(
	ctx context.Context,
	logger *telemetry.Logger,
) error {
	cfg := installer.deps.Catalog.MacPatchConfig()
	if cfg == nil || !cfg.Enabled {
		return nil
	}

	patchScript := cfg.PatchScript
	if patchScript == "" {
		patchScript = filepath.Join(
			installer.deps.Env.Getenv("DOTDOTFILES"),
			"bash",
			"setup",
			"platform",
			"patch-etc-zsh.bash",
		)
	}

	patchScript = installer.deps.Paths.ResolveConfigPath(
		patchScript,
		installer.deps.Env.Getenv("DOTDOTFILES"),
	)

	zprofilePath := cfg.ZProfilePath
	if zprofilePath == "" {
		zprofilePath = "/etc/zprofile"
	}

	zshrcPath := cfg.ZshrcPath
	if zshrcPath == "" {
		zshrcPath = "/etc/zshrc"
	}

	if cfg.Sentinel == "" {
		cfg.Sentinel = "# DOTFILES_PERF_PATCH_V4"
	}

	zprofile, err := installer.deps.Files.ReadFile(zprofilePath)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			if logger != nil {
				logger.WarnContextWithErr(ctx, "read zprofile", err)
			}

			return fmt.Errorf("read zprofile: %w", err)
		}

		return nil
	}

	zshrc, err := installer.deps.Files.ReadFile(zshrcPath)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			if logger != nil {
				logger.WarnContextWithErr(ctx, "read zshrc", err)
			}

			return fmt.Errorf("read zshrc: %w", err)
		}

		return nil
	}

	if strings.Contains(string(zprofile), cfg.Sentinel) &&
		strings.Contains(string(zshrc), cfg.Sentinel) {
		return nil
	}

	if !installer.deps.Sudo.HasSudoAccess(ctx, logger) {
		return nil
	}

	if err := installer.deps.Commands.RunWithLogger(
		ctx,
		logger,
		"sudo",
		"bash",
		patchScript,
	); err != nil {
		slog.WarnContext(ctx, "running sudo bash", "err", err)
		return fmt.Errorf("running sudo bash: %w", err)
	}

	return nil
}

func (installer *Installer) installMacPackages(
	ctx context.Context,
	request platform.Request,
) error {
	if !installer.deps.Lookup.HasCommand("brew") {
		return errMissingHomebrew
	}

	cfg := installer.deps.Catalog.PackageConfig()
	if cfg == nil {
		return errMissingPackageConfig
	}

	var failures error
	if request.Extensive {
		if err := installer.brew(ctx, request.Logger, "update", "--quiet"); err != nil {
			if request.StrictMode {
				return err
			}

			failures = err
		}
	}

	for _, step := range []func(context.Context, *catalog.PackageConfig, platform.Request) error{
		installer.trustMacTapPackages,
		installer.uninstallConflictingSpeedtestFormulae,
		installer.installMacFormulae,
		installer.installMacCasks,
	} {
		if err := step(ctx, cfg, request); err != nil {
			if request.StrictMode {
				return err
			}

			failures = errors.Join(failures, err)
		}
	}

	pinErr := installer.pinInstalledCasks(ctx, cfg.BrewPinnedCasks, request.Logger)
	if pinErr != nil {
		slog.WarnContext(ctx, "verifying Homebrew cask pins", "err", pinErr)
		if request.StrictMode {
			return pinErr
		}

		failures = errors.Join(failures, pinErr)
	}

	if !request.Extensive {
		return failures
	}

	issues, upgradeErr := homebrew.Upgrade(
		ctx,
		installer.deps.Commands,
		homebrew.Options{
			Casks:   pinErr == nil,
			Strict:  request.StrictMode,
			Log:     request.Logger,
			LogPath: common.SyncLogPath(),
		},
	)
	failures = errors.Join(failures, upgradeErr)
	if len(issues) > 0 {
		failures = errors.Join(failures, platform.PackageErrors(issues))
	}

	if pinErr != nil {
		slog.WarnContext(ctx, "skipping cask upgrades", "err", pinErr)

		return fmt.Errorf("skipping cask upgrades: %w", failures)
	}

	return failures
}

func (installer *Installer) brew(
	ctx context.Context,
	logger *telemetry.Logger,
	args ...string,
) error {
	if err := installer.deps.Commands.RunWithLogger(ctx, logger, "brew", args...); err != nil {
		slog.WarnContext(ctx, "running brew", "args", args, "err", err)

		return fmt.Errorf("running brew %s: %w", strings.Join(args, " "), err)
	}

	return nil
}

func (installer *Installer) pinInstalledCasks(
	ctx context.Context,
	casks []string,
	logger *telemetry.Logger,
) error {
	if len(casks) == 0 {
		return nil
	}

	installed, err := installer.deps.Commands.Output(ctx, "brew", "list", "--cask")
	if err != nil {
		slog.WarnContext(ctx, "reading installed Homebrew casks before pinning", "err", err)

		return fmt.Errorf("list installed Homebrew casks: %w", err)
	}

	pins, err := installer.deps.Commands.Output(ctx, "brew", "list", "--cask", "--pinned")
	if err != nil {
		slog.WarnContext(ctx, "reading pinned Homebrew casks", "err", err)

		return fmt.Errorf("list pinned Homebrew casks: %w", err)
	}

	for _, cask := range casks {
		token := filepath.Base(cask)
		if !slices.Contains(strings.Fields(installed), token) ||
			slices.Contains(strings.Fields(pins), token) {
			continue
		}

		if err := installer.brew(ctx, logger, "pin", "--cask", cask); err != nil {
			return err
		}

		pins, err = installer.deps.Commands.Output(ctx, "brew", "list", "--cask", "--pinned")
		if err != nil {
			slog.WarnContext(ctx, "verifying Homebrew cask pin", "cask", cask, "err", err)

			return fmt.Errorf("verify Homebrew pin for %s: %w", cask, err)
		}

		if !slices.Contains(strings.Fields(pins), token) {
			slog.WarnContext(ctx, "missing Homebrew cask pin", "cask", cask)

			return fmt.Errorf("%w: %s", errMissingCaskPin, cask)
		}
	}

	return nil
}

const (
	brewTrustCommand              = "trust"
	officialOoklaSpeedtestFormula = "teamookla/speedtest/speedtest"
	homebrewSpeedtestGoFormula    = "speedtest-go"
	homebrewSpeedtestCLIFormula   = "speedtest-cli"
)

func (installer *Installer) trustMacTapPackages(
	ctx context.Context,
	cfg *catalog.PackageConfig,
	request platform.Request,
) error {
	if !installer.deps.Commands.CommandSucceeds(ctx, "brew", brewTrustCommand, "--help") {
		return nil
	}

	formulae := tapQualifiedNames(slices.Concat(cfg.CommonPackages, cfg.BrewSpecific))
	casks := tapQualifiedNames(slices.Collect(maps.Keys(cfg.BrewCasks)))
	var commands [][]string

	for _, tap := range tapRepositoryNames(slices.Concat(formulae, casks)) {
		commands = append(commands, []string{brewTrustCommand, tap})
	}

	for _, name := range formulae {
		commands = append(commands, []string{brewTrustCommand, "--formula", name})
	}

	for _, name := range casks {
		commands = append(commands, []string{brewTrustCommand, "--cask", name})
	}

	var failures error

	for _, args := range commands {
		if err := installer.brew(ctx, request.Logger, args...); err != nil {
			if request.StrictMode {
				return err
			}

			failures = errors.Join(failures, err)
		}
	}

	return failures
}

func tapQualifiedNames(names []string) []string {
	seen := make(map[string]struct{})
	out := make([]string, 0)

	for _, name := range names {
		if strings.Count(name, "/") != 2 {
			continue
		}

		if _, ok := seen[name]; ok {
			continue
		}

		seen[name] = struct{}{}
		out = append(out, name)
	}

	slices.Sort(out)

	return out
}

func tapRepositoryNames(qualified []string) []string {
	seen := make(map[string]struct{})
	out := make([]string, 0)

	for _, name := range qualified {
		if strings.Count(name, "/") != 2 {
			continue
		}

		last := strings.LastIndex(name, "/")
		if last <= 0 {
			continue
		}

		full := name[:last]
		if _, ok := seen[full]; ok {
			continue
		}

		seen[full] = struct{}{}
		out = append(out, full)
	}

	slices.Sort(out)

	return out
}

func catalogIncludesFormula(cfg *catalog.PackageConfig, formula string) bool {
	if cfg == nil {
		return false
	}

	return slices.Contains(cfg.CommonPackages, formula) ||
		slices.Contains(cfg.BrewSpecific, formula)
}

func (installer *Installer) uninstallConflictingSpeedtestFormulae(
	ctx context.Context,
	cfg *catalog.PackageConfig,
	request platform.Request,
) error {
	if !catalogIncludesFormula(cfg, officialOoklaSpeedtestFormula) {
		return nil
	}

	var failures error

	for _, name := range []string{homebrewSpeedtestGoFormula, homebrewSpeedtestCLIFormula} {
		if !installer.brewFormulaInstalled(ctx, name) {
			continue
		}

		if err := installer.brew(ctx, request.Logger, "uninstall", "--formula", name); err != nil {
			if request.StrictMode {
				return err
			}

			failures = errors.Join(failures, err)
		}
	}

	return failures
}

func (installer *Installer) installMacFormulae(
	ctx context.Context,
	cfg *catalog.PackageConfig,
	request platform.Request,
) error {
	seen := make(map[string]bool)
	args := []string{"install"}

	for _, item := range slices.Concat(cfg.CommonPackages, cfg.BrewSpecific) {
		name := brewPackageName(item)
		if name == "" || seen[name] {
			continue
		}

		seen[name] = true
		if !installer.brewFormulaInstalled(ctx, name) {
			args = append(args, name)
		}
	}

	if len(args) == 1 {
		return nil
	}

	return installer.brew(ctx, request.Logger, args...)
}

func (installer *Installer) installMacCasks(
	ctx context.Context,
	cfg *catalog.PackageConfig,
	request platform.Request,
) error {
	if len(cfg.BrewCasks) == 0 {
		return nil
	}

	output, err := installer.deps.Commands.Output(ctx, "brew", "list", "--cask")
	if err != nil {
		slog.WarnContext(ctx, "reading installed Homebrew casks before installation", "err", err)

		return fmt.Errorf("list installed Homebrew casks: %w", err)
	}

	installed := strings.Fields(output)
	var failures error

	for _, cask := range slices.Sorted(maps.Keys(cfg.BrewCasks)) {
		if slices.Contains(installed, filepath.Base(cask)) {
			continue
		}

		app := cfg.BrewCasks[cask]
		if app != "" && installer.macCaskAppExists(app, installer.deps.Env.Getenv("HOME")) {
			continue
		}

		if err := installer.brew(ctx, request.Logger, "install", "--cask", cask); err != nil {
			if request.StrictMode {
				return err
			}

			failures = errors.Join(failures, err)
		}
	}

	return failures
}

func (installer *Installer) macCaskAppExists(app string, home string) bool {
	return slices.ContainsFunc(
		installer.macCaskAppPaths(app, home),
		installer.deps.Files.PathExists,
	)
}

func (installer *Installer) macCaskAppPaths(app string, home string) []string {
	appNames := []string{app}
	if !strings.HasSuffix(app, ".app") {
		appNames = append(appNames, app+".app")
	}

	applicationsDirs := []string{"/Applications"}
	if home != "" {
		applicationsDirs = append(applicationsDirs, filepath.Join(home, "Applications"))
	}

	paths := make([]string, 0, len(appNames)*len(applicationsDirs))
	for _, applicationsDir := range applicationsDirs {
		for _, appName := range appNames {
			paths = append(paths, filepath.Clean(filepath.Join(applicationsDir, appName)))
		}
	}

	return paths
}

func (installer *Installer) brewFormulaInstalled(ctx context.Context, formula string) bool {
	return installer.deps.Commands.CommandSucceeds(ctx, "brew", "list", "--formula", formula)
}

func brewPackageName(packageName string) string {
	if packageName == "tshark" {
		return "wireshark"
	}

	return packageName
}

type realDeps struct{}

func commandEnvironment(command string) []string {
	var env []string
	if command == "brew" {
		env = append(
			os.Environ(),
			"HOMEBREW_NO_AUTO_UPDATE=1",
			"HOMEBREW_NO_INSTALL_UPGRADE=1",
			"HOMEBREW_NO_INSTALL_CLEANUP=1",
			"HOMEBREW_NO_COLOR=1",
		)
	}

	return env
}

func (realDeps) Capture(
	ctx context.Context,
	command string,
	args ...string,
) (string, string, error) {
	slog.InfoContext(ctx, "capturing command output", "command", command)
	var stdout, stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, command, args...)
	cmd.Env = commandEnvironment(command)
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()

	return stdout.String(), stderr.String(), err
}

func (realDeps) RunWithLogger(
	ctx context.Context,
	logger *telemetry.Logger,
	command string,
	args ...string,
) error {
	env := commandEnvironment(command)
	if err := cmdexec.RunWithLoggerAndEnv(ctx, logger, env, command, args...); err != nil {
		slog.WarnContext(ctx, "platform/macos: run command", "command", command, "err", err)
		return fmt.Errorf("run %s: %w", command, err)
	}

	return nil
}

func (realDeps) Output(ctx context.Context, command string, args ...string) (string, error) {
	output, err := cmdexec.Output(ctx, command, args...)
	if err != nil {
		if command != defaultsCommand || len(args) == 0 || args[0] != "read-type" ||
			!missingPreference(err) {
			slog.WarnContext(ctx, "reading command output", "command", command, "err", err)
		}

		return output, fmt.Errorf("read output from %s: %w", command, err)
	}

	return output, nil
}

func (realDeps) CommandSucceeds(ctx context.Context, command string, args ...string) bool {
	_, err := cmdexec.OutputWithLoggerAndEnv(ctx, nil, nil, command, args...)
	return err == nil
}

func (realDeps) HasCommand(name string) bool {
	return runner.HasCommand(name)
}

func (realDeps) DownloadToTempFile(
	ctx context.Context,
	logger *telemetry.Logger,
	fileURL string,
) (string, error) {
	path, err := tools.DownloadToTempFile(ctx, logger, fileURL)
	if err != nil {
		slog.WarnContext(ctx, "platform/macos: download file", "url", fileURL, "err", err)
		return "", fmt.Errorf("download %s: %w", fileURL, err)
	}

	return path, nil
}

func (realDeps) MkdirAll(path string, perm os.FileMode) error {
	if err := os.MkdirAll(path, perm); err != nil {
		slog.Warn("platform/macos: mkdir", "path", path, "err", err)
		return fmt.Errorf("mkdir %s: %w", path, err)
	}

	return nil
}

func (realDeps) PathExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func (realDeps) ReadFile(path string) ([]byte, error) {
	content, err := os.ReadFile(path)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			slog.Warn("platform/macos: read file", "path", path, "err", err)
		}

		return nil, fmt.Errorf("read %s: %w", path, err)
	}

	return content, nil
}

func (realDeps) Remove(path string) error {
	slog.Debug("platform/macos: remove file", "path", path)
	if err := os.Remove(path); err != nil {
		slog.Warn("platform/macos: remove file", "path", path, "err", err)
		return fmt.Errorf("remove %s: %w", path, err)
	}

	return nil
}

func (realDeps) Getenv(key string) string {
	return os.Getenv(key)
}

func (realDeps) PackageConfig() *catalog.PackageConfig {
	return catalog.DefaultPackageConfig()
}

func (realDeps) MacConfig() *catalog.MacConfig {
	return catalog.DefaultMacConfig()
}

func (realDeps) MacPatchConfig() *catalog.MacPatchConfig {
	return catalog.DefaultMacPatchConfig()
}

func (realDeps) ResolveConfigPath(value string, dotfiles string) string {
	return util.ResolveConfigPath(value, dotfiles)
}

func (realDeps) HasSudoAccess(ctx context.Context, logger *telemetry.Logger) bool {
	return common.HasSudoAccess(ctx, logger)
}
