package macos

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"goodkind.io/.dotfiles/internal/catalog"
	"goodkind.io/.dotfiles/internal/sync/platform"
	"goodkind.io/.dotfiles/internal/telemetry"
)

type commandCall struct {
	command string
	args    []string
}

type fakeCommands struct {
	runCalls   []commandCall
	runErrs    map[string]error
	succeeds   map[string]bool
	outputs    map[string]string
	outputErrs map[string]error
	ignorePin  bool
}

func (commands *fakeCommands) RunWithLogger(
	_ context.Context,
	_ *telemetry.Logger,
	command string,
	args ...string,
) error {
	commands.runCalls = append(
		commands.runCalls,
		commandCall{command: command, args: append([]string{}, args...)},
	)
	if err, ok := commands.runErrs[commandKey(command, args...)]; ok {
		return err
	}

	if command == "defaults" && len(args) == 5 && args[0] == "write" {
		kind, value := "Type is string", args[4]
		if args[3] == "-bool" {
			kind = "Type is boolean"
			value = "0"
			if args[4] == "true" {
				value = "1"
			}
		}

		commands.outputs[commandKey(command, "read-type", args[1], args[2])] = kind + "\n"
		commands.outputs[commandKey(command, "read", args[1], args[2])] = value + "\n"
	}

	if command == "brew" && len(args) == 3 && args[1] == "--cask" && commands.outputs != nil {
		switch args[0] {
		case "install":
			commands.outputs[commandKey("brew", "list", "--cask")] += args[2] + "\n"
		case "pin":
			if !commands.ignorePin {
				commands.outputs[commandKey("brew", "list", "--cask", "--pinned")] += args[2] + "\n"
			}
		}
	}

	return nil
}

func (commands *fakeCommands) Capture(
	ctx context.Context,
	command string,
	args ...string,
) (string, string, error) {
	if args[0] == "outdated" {
		out, err := commands.Output(ctx, command, args...)
		return out, "", err
	}

	return "", "", commands.RunWithLogger(ctx, nil, command, args...)
}

func (commands *fakeCommands) Output(
	_ context.Context,
	command string,
	args ...string,
) (string, error) {
	key := commandKey(command, args...)

	return commands.outputs[key], commands.outputErrs[key]
}

func (commands *fakeCommands) CommandSucceeds(
	_ context.Context,
	command string,
	args ...string,
) bool {
	return commands.succeeds[commandKey(command, args...)]
}

type fakeLookup struct {
	commands map[string]bool
}

func (lookup fakeLookup) HasCommand(name string) bool {
	return lookup.commands[name]
}

type fakeDownloader struct {
	path string
	url  string
	err  error
}

func (downloader *fakeDownloader) DownloadToTempFile(
	_ context.Context,
	_ *telemetry.Logger,
	fileURL string,
) (string, error) {
	downloader.url = fileURL
	if downloader.err != nil {
		return "", downloader.err
	}

	return downloader.path, nil
}

type fakeFiles struct {
	readFiles   map[string][]byte
	readErrs    map[string]error
	existing    map[string]bool
	removeCalls []string
	mkdirCalls  []string
}

func (files *fakeFiles) MkdirAll(path string, _ os.FileMode) error {
	files.mkdirCalls = append(files.mkdirCalls, path)
	return nil
}

func (files *fakeFiles) ReadFile(path string) ([]byte, error) {
	if err, ok := files.readErrs[path]; ok {
		return nil, err
	}

	content, ok := files.readFiles[path]
	if !ok {
		return nil, os.ErrNotExist
	}

	return content, nil
}

func (files *fakeFiles) Remove(path string) error {
	files.removeCalls = append(files.removeCalls, path)
	return nil
}

func (files *fakeFiles) PathExists(path string) bool {
	return files.existing[path]
}

type fakeEnv struct {
	values map[string]string
}

func (env fakeEnv) Getenv(key string) string {
	return env.values[key]
}

type fakeCatalog struct {
	macConfig      *catalog.MacConfig
	packageConfig  *catalog.PackageConfig
	macPatchConfig *catalog.MacPatchConfig
}

func (catalog fakeCatalog) MacConfig() *catalog.MacConfig {
	return catalog.macConfig
}

func (catalog fakeCatalog) PackageConfig() *catalog.PackageConfig {
	return catalog.packageConfig
}

func (catalog fakeCatalog) MacPatchConfig() *catalog.MacPatchConfig {
	return catalog.macPatchConfig
}

type fakePaths struct{}

func (fakePaths) ResolveConfigPath(value string, _ string) string {
	return value
}

type fakeSudo struct {
	allowed bool
}

func (sudo fakeSudo) HasSudoAccess(context.Context, *telemetry.Logger) bool {
	return sudo.allowed
}

func TestMacCaskAppPathsChecksAppBundleSuffix(t *testing.T) {
	t.Parallel()

	installer := &Installer{}
	home := filepath.Join(string(filepath.Separator), "tmp", "home")

	got := installer.macCaskAppPaths("Visual Studio Code", home)
	want := []string{
		filepath.Join(string(filepath.Separator), "Applications", "Visual Studio Code"),
		filepath.Join(string(filepath.Separator), "Applications", "Visual Studio Code.app"),
		filepath.Join(home, "Applications", "Visual Studio Code"),
		filepath.Join(home, "Applications", "Visual Studio Code.app"),
	}

	if !reflect.DeepEqual(got, want) {
		t.Fatalf("macCaskAppPaths() = %#v, want %#v", got, want)
	}
}

func TestMacCaskAppPathsDoesNotDuplicateAppSuffix(t *testing.T) {
	t.Parallel()

	installer := &Installer{}
	home := filepath.Join(string(filepath.Separator), "tmp", "home")

	got := installer.macCaskAppPaths("Ghostty.app", home)
	want := []string{
		filepath.Join(string(filepath.Separator), "Applications", "Ghostty.app"),
		filepath.Join(home, "Applications", "Ghostty.app"),
	}

	if !reflect.DeepEqual(got, want) {
		t.Fatalf("macCaskAppPaths() = %#v, want %#v", got, want)
	}
}

func TestMacCaskAppExistsFindsHomeAppBundle(t *testing.T) {
	t.Parallel()

	home := t.TempDir()
	appPath := filepath.Join(home, "Applications", "Ghostty.app")
	installer := &Installer{
		deps: Deps{
			Files: &fakeFiles{
				existing: map[string]bool{appPath: true},
			},
		},
	}

	if !installer.macCaskAppExists("Ghostty", home) {
		t.Fatal("macCaskAppExists() = false, want true")
	}
}

func TestEnsureHomebrewInstalledDownloadsAndRunsInstaller(t *testing.T) {
	t.Parallel()

	commands := &fakeCommands{}
	downloader := &fakeDownloader{path: "/tmp/homebrew-install.sh"}
	files := &fakeFiles{}
	installer := &Installer{
		deps: Deps{
			Commands: commands,
			Lookup: fakeLookup{
				commands: map[string]bool{
					"brew": false,
				},
			},
			Download: downloader,
			Files:    files,
		},
	}

	err := installer.ensureHomebrewInstalled(context.Background(), nil)
	if err != nil {
		t.Fatalf("ensureHomebrewInstalled() returned error: %v", err)
	}

	if downloader.url != "https://raw.githubusercontent.com/Homebrew/install/HEAD/install.sh" {
		t.Fatalf("download URL = %q", downloader.url)
	}

	if len(commands.runCalls) != 1 {
		t.Fatalf("run call count = %d, want 1", len(commands.runCalls))
	}

	if commands.runCalls[0].command != "bash" ||
		!reflect.DeepEqual(commands.runCalls[0].args, []string{"/tmp/homebrew-install.sh"}) {
		t.Fatalf("run call = %#v, want bash installer", commands.runCalls[0])
	}

	if !reflect.DeepEqual(files.removeCalls, []string{"/tmp/homebrew-install.sh"}) {
		t.Fatalf("remove calls = %#v, want installer cleanup", files.removeCalls)
	}
}

func configuredMacDefaults(t *testing.T) (*Installer, *fakeCommands) {
	t.Helper()

	commands := &fakeCommands{outputs: make(map[string]string)}
	installer := &Installer{
		deps: Deps{
			Commands: commands,
			Env:      fakeEnv{values: map[string]string{"HOME": "/home/test"}},
			Files:    &fakeFiles{existing: map[string]bool{"/home/test/Screenshots": true}},
			Catalog: fakeCatalog{
				macConfig: &catalog.MacConfig{ScreenshotDir: "$HOME/Screenshots"},
			},
		},
	}
	if err := installer.runMacDefaults(t.Context(), nil); err != nil {
		t.Fatal(err)
	}

	commands.runCalls = nil

	return installer, commands
}

func TestMatchingDefaultsDoNotRewriteOrRestart(t *testing.T) {
	t.Parallel()

	installer, commands := configuredMacDefaults(t)
	if err := installer.runMacDefaults(t.Context(), nil); err != nil {
		t.Fatal(err)
	}

	if len(commands.runCalls) != 0 {
		t.Fatalf("unchanged settings triggered commands: %#v", commands.runCalls)
	}
}

func TestDefaultsRestartOnlyAffectedServices(t *testing.T) {
	t.Parallel()

	installer, commands := configuredMacDefaults(t)
	commands.outputs[commandKey(
		"defaults",
		"read-type",
		"com.apple.finder",
		"ShowPathbar",
	)] = "Type is string\n"
	commands.outputs[commandKey("defaults", "read", "com.apple.finder", "ShowStatusBar")] = "0\n"
	commands.outputs[commandKey(
		"defaults",
		"read",
		"com.google.Chrome",
		"BuiltInDnsClientEnabled",
	)] = "1\n"

	if err := installer.runMacDefaults(t.Context(), nil); err != nil {
		t.Fatal(err)
	}

	want := []commandCall{
		{
			command: "defaults",
			args:    []string{"write", "com.apple.finder", "ShowPathbar", "-bool", "true"},
		},
		{
			command: "defaults",
			args:    []string{"write", "com.apple.finder", "ShowStatusBar", "-bool", "true"},
		},
		{
			command: "defaults",
			args: []string{
				"write",
				"com.google.Chrome",
				"BuiltInDnsClientEnabled",
				"-bool",
				"false",
			},
		},
		{command: "killall", args: []string{"Finder"}},
	}
	if !reflect.DeepEqual(commands.runCalls, want) {
		t.Fatalf("got %#v, want %#v", commands.runCalls, want)
	}
}

func TestMissingScreenshotPreferenceRestartsSystemUIServer(t *testing.T) {
	t.Parallel()

	installer, commands := configuredMacDefaults(t)
	commands.outputErrs = map[string]error{
		commandKey("defaults", "read-type", "com.apple.screencapture", "location"): &exec.ExitError{
			Stderr: []byte(
				"Error: Could not find key 'location' in domain 'com.apple.screencapture'.",
			),
		},
	}
	if err := installer.runMacDefaults(t.Context(), nil); err != nil {
		t.Fatal(err)
	}

	want := []commandCall{
		{
			command: "defaults",
			args: []string{
				"write",
				"com.apple.screencapture",
				"location",
				"-string",
				"/home/test/Screenshots",
			},
		},
		{command: "killall", args: []string{"SystemUIServer"}},
	}
	if !reflect.DeepEqual(commands.runCalls, want) {
		t.Fatalf("got %#v, want %#v", commands.runCalls, want)
	}
}

func TestFailedDefaultWriteDoesNotRestartDock(t *testing.T) {
	t.Parallel()

	installer, commands := configuredMacDefaults(t)
	commands.outputs[commandKey("defaults", "read", "com.apple.dock", "mineffect")] = "scale\n"
	commands.runErrs = map[string]error{
		commandKey(
			"defaults",
			"write",
			"com.apple.dock",
			"mineffect",
			"-string",
			"suck",
		): os.ErrPermission,
	}

	err := installer.runMacDefaults(t.Context(), nil)
	if !errors.Is(err, os.ErrPermission) || len(commands.runCalls) != 1 {
		t.Fatalf("got %v from %#v", err, commands.runCalls)
	}
}

func TestInstallTouchIDHelperRecognizesActiveRules(t *testing.T) {
	t.Parallel()

	for _, test := range []struct {
		name, path, content string
		wantInstall         bool
	}{
		{"local rule", "/etc/pam.d/sudo_local", "auth sufficient pam_tid.so", false},
		{
			"legacy rule",
			"/etc/pam.d/sudo",
			"  auth\tsufficient /usr/lib/pam/pam_tid.so # active",
			false,
		},
		{"comment", "/etc/pam.d/sudo_local", "#auth sufficient pam_tid.so", true},
		{"unrelated module", "/etc/pam.d/sudo", "auth sufficient pam_other.so # pam_tid.so", true},
	} {
		t.Run(
			test.name,
			func(t *testing.T) {
				t.Parallel()

				commands := &fakeCommands{}
				download := &fakeDownloader{path: "helper.sh"}
				installer := &Installer{
					deps: Deps{
						Files: &fakeFiles{
							readFiles: map[string][]byte{
								test.path: []byte(test.content),
							},
						},
						Commands: commands,
						Download: download,
					},
				}
				if err := installer.installTouchIDHelper(t.Context(), nil); err != nil {
					t.Fatal(err)
				}

				ran := containsCommandCall(commands.runCalls, "sh", []string{"helper.sh"})
				if ran != test.wantInstall || (download.url != "") != test.wantInstall {
					t.Fatalf(
						"downloaded=%v ran=%v want=%v",
						download.url != "",
						ran,
						test.wantInstall,
					)
				}
			},
		)
	}
}

func TestInstallMacPackagesStrictModeReturnsUpdateError(t *testing.T) {
	t.Parallel()

	commands := &fakeCommands{
		runErrs: map[string]error{
			commandKey("brew", "update", "--quiet"): errors.New("brew update failed"),
		},
	}
	installer := &Installer{
		deps: Deps{
			Commands: commands,
			Lookup: fakeLookup{
				commands: map[string]bool{
					"brew": true,
				},
			},
			Catalog: fakeCatalog{
				packageConfig: &catalog.PackageConfig{},
			},
		},
	}

	err := installer.installMacPackages(
		t.Context(),
		platform.Request{StrictMode: true, Extensive: true},
	)
	if err == nil || !strings.Contains(err.Error(), "running brew update") {
		t.Fatalf("installMacPackages() error = %v, want brew update error", err)
	}
}

func TestInstallMacPackagesTrustsTapQualifiedFormulae(t *testing.T) {
	t.Parallel()

	commands := &fakeCommands{
		succeeds: map[string]bool{
			commandKey("brew", "trust", "--help"):                      true,
			commandKey("brew", "list", "--formula", "bat"):             true,
			commandKey("brew", "list", "--formula", "MisterTea/et/et"): true,
		},
	}
	installer := &Installer{
		deps: Deps{
			Commands: commands,
			Lookup: fakeLookup{
				commands: map[string]bool{
					"brew": true,
				},
			},
			Catalog: fakeCatalog{
				packageConfig: &catalog.PackageConfig{
					BrewSpecific: []string{"bat", "MisterTea/et/et"},
				},
			},
		},
	}

	if err := installer.installMacPackages(t.Context(), platform.Request{}); err != nil {
		t.Fatalf("installMacPackages() returned error: %v", err)
	}

	want := []commandCall{
		{command: "brew", args: []string{"trust", "MisterTea/et"}},
		{command: "brew", args: []string{"trust", "--formula", "MisterTea/et/et"}},
	}
	if !reflect.DeepEqual(commands.runCalls, want) {
		t.Fatalf("standard formula operations = %#v, want %#v", commands.runCalls, want)
	}
}

func TestInstallMacPackagesTrustsTapQualifiedCasks(t *testing.T) {
	t.Parallel()

	commands := &fakeCommands{
		succeeds: map[string]bool{
			commandKey("brew", "trust", "--help"): true,
		},
		outputs: map[string]string{commandKey("brew", "list", "--cask"): "ghostty\nsome-cask\n"},
	}
	installer := &Installer{
		deps: Deps{
			Commands: commands,
			Lookup: fakeLookup{
				commands: map[string]bool{
					"brew": true,
				},
			},
			Catalog: fakeCatalog{
				packageConfig: &catalog.PackageConfig{
					BrewCasks: map[string]string{
						"ghostty":                     "Ghostty",
						"someuser/some-tap/some-cask": "",
					},
				},
			},
		},
	}

	if err := installer.installMacPackages(t.Context(), platform.Request{}); err != nil {
		t.Fatalf("installMacPackages() returned error: %v", err)
	}

	want := []commandCall{
		{command: "brew", args: []string{"trust", "someuser/some-tap"}},
		{command: "brew", args: []string{"trust", "--cask", "someuser/some-tap/some-cask"}},
	}
	if !reflect.DeepEqual(commands.runCalls, want) {
		t.Fatalf("standard cask operations = %#v, want %#v", commands.runCalls, want)
	}
}

func TestTapQualifiedNamesRequiresOwnerTapNameShape(t *testing.T) {
	t.Parallel()

	got := tapQualifiedNames([]string{
		"bat",
		"homebrew/cask-fonts",
		"a/b/c/d",
		"MisterTea/et/et",
		"someuser/some-tap/some-cask",
	})
	want := []string{"MisterTea/et/et", "someuser/some-tap/some-cask"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("tapQualifiedNames() = %#v, want %#v", got, want)
	}
}

func TestTapRepositoryNamesUsesOwnerAndTap(t *testing.T) {
	t.Parallel()

	got := tapRepositoryNames([]string{
		"bat",
		"MisterTea/et/et",
		"openai/tools/softnet",
		"openai/tools/tart",
		"teamookla/speedtest/speedtest",
		"someuser/some-tap/some-cask",
	})
	want := []string{"MisterTea/et", "openai/tools", "someuser/some-tap", "teamookla/speedtest"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("tapRepositoryNames() = %#v, want %#v", got, want)
	}
}

func TestInstallMacPackagesUninstallsSpeedtestGoBeforeOfficialCLI(t *testing.T) {
	t.Parallel()

	commands := &fakeCommands{
		succeeds: map[string]bool{
			commandKey("brew", "trust", "--help"):                                    true,
			commandKey("brew", "list", "--formula", "speedtest-go"):                  true,
			commandKey("brew", "list", "--formula", "teamookla/speedtest/speedtest"): false,
		},
	}
	installer := &Installer{
		deps: Deps{
			Commands: commands,
			Lookup: fakeLookup{
				commands: map[string]bool{
					"brew": true,
				},
			},
			Catalog: fakeCatalog{
				packageConfig: &catalog.PackageConfig{
					BrewSpecific: []string{"teamookla/speedtest/speedtest"},
				},
			},
		},
	}

	if err := installer.installMacPackages(t.Context(), platform.Request{}); err != nil {
		t.Fatalf("installMacPackages() returned error: %v", err)
	}

	if !containsCommandCall(
		commands.runCalls,
		"brew",
		[]string{"uninstall", "--formula", "speedtest-go"},
	) {
		t.Fatal("expected brew uninstall --formula speedtest-go")
	}

	if !containsCommandCall(
		commands.runCalls,
		"brew",
		[]string{"install", "teamookla/speedtest/speedtest"},
	) {
		t.Fatal("expected brew install teamookla/speedtest/speedtest")
	}

	uninstallIndex := commandCallIndex(
		commands.runCalls,
		"brew",
		[]string{"uninstall", "--formula", "speedtest-go"},
	)
	installIndex := commandCallIndex(
		commands.runCalls,
		"brew",
		[]string{"install", "teamookla/speedtest/speedtest"},
	)
	if uninstallIndex < 0 || installIndex < 0 || uninstallIndex > installIndex {
		t.Fatalf(
			"uninstall index %d, install index %d, want uninstall before install",
			uninstallIndex,
			installIndex,
		)
	}
}

func containsCommandCall(calls []commandCall, command string, args []string) bool {
	return commandCallIndex(calls, command, args) >= 0
}

func commandCallIndex(calls []commandCall, command string, args []string) int {
	for index, call := range calls {
		if call.command != command {
			continue
		}

		if reflect.DeepEqual(call.args, args) {
			return index
		}
	}

	return -1
}

func newCaskInstaller() (*Installer, *fakeCommands, *fakeFiles) {
	commands := &fakeCommands{
		succeeds: make(map[string]bool),
		outputs: map[string]string{
			commandKey("brew", "list", "--cask", "--pinned"): "manual-pin\n",
			commandKey(
				"brew",
				"outdated",
				"--json=v2",
				"--greedy",
			): `{"formulae":[{"name":"tool"},{"name":"other","pinned":true}],"casks":[{"name":"app"},{"name":"google-chrome","pinned":true}]}`,
		},
	}
	files := &fakeFiles{existing: make(map[string]bool)}
	installer := &Installer{
		deps: Deps{
			Commands: commands,
			Files:    files,
			Env:      fakeEnv{},
			Lookup:   fakeLookup{commands: map[string]bool{"brew": true}},
			Catalog: fakeCatalog{
				packageConfig: &catalog.PackageConfig{
					BrewCasks:       map[string]string{"google-chrome": "Google Chrome"},
					BrewPinnedCasks: []string{"google-chrome"},
				},
			},
		},
	}

	return installer, commands, files
}

func TestInstallMacPackagesPinsManagedCasksOnce(t *testing.T) {
	t.Parallel()
	installer, commands, _ := newCaskInstaller()

	for range 2 {
		if err := installer.installMacPackages(t.Context(), platform.Request{}); err != nil {
			t.Fatal(err)
		}
	}

	want := []commandCall{
		{command: "brew", args: []string{"install", "--cask", "google-chrome"}},
		{command: "brew", args: []string{"pin", "--cask", "google-chrome"}},
	}
	if !reflect.DeepEqual(commands.runCalls, want) {
		t.Fatalf("consecutive standard syncs ran %#v, want %#v", commands.runCalls, want)
	}
}

func TestInstallMacPackagesLeavesUnmanagedAppsAlone(t *testing.T) {
	t.Parallel()
	installer, commands, files := newCaskInstaller()
	files.existing["/Applications/Google Chrome.app"] = true
	if err := installer.installMacPackages(t.Context(), platform.Request{}); err != nil {
		t.Fatal(err)
	}

	if len(commands.runCalls) != 0 {
		t.Fatalf("unexpected changes to an unmanaged app: %#v", commands.runCalls)
	}
}

func TestInstallMacPackagesPinsBeforeExtensiveUpgrades(t *testing.T) {
	t.Parallel()
	installer, commands, _ := newCaskInstaller()
	commands.outputs[commandKey("brew", "list", "--cask")] = "google-chrome\n"
	if err := installer.installMacPackages(
		t.Context(),
		platform.Request{Extensive: true},
	); err != nil {
		t.Fatal(err)
	}

	want := []commandCall{
		{command: "brew", args: []string{"update", "--quiet"}},
		{command: "brew", args: []string{"pin", "--cask", "google-chrome"}},
		{command: "brew", args: []string{"upgrade", "--no-ask", "--formula", "tool"}},
		{command: "brew", args: []string{"upgrade", "--no-ask", "--cask", "--greedy", "app"}},
	}
	if !reflect.DeepEqual(commands.runCalls, want) {
		t.Fatalf("extensive operations = %#v, want %#v", commands.runCalls, want)
	}
}

func TestInstallMacPackagesBlocksCaskUpgradeWithoutVerifiedPin(t *testing.T) {
	t.Parallel()
	failure := errors.New("Homebrew command failed")

	for _, test := range []struct {
		name      string
		configure func(*fakeCommands)
	}{
		{
			"pin failure",
			func(commands *fakeCommands) {
				commands.runErrs = map[string]error{
					commandKey("brew", "pin", "--cask", "google-chrome"): failure,
				}
			},
		},
		{"missing pin", func(commands *fakeCommands) { commands.ignorePin = true }},
		{
			"listing failure",
			func(commands *fakeCommands) {
				commands.outputErrs = map[string]error{
					commandKey("brew", "list", "--cask", "--pinned"): failure,
				}
			},
		},
	} {
		t.Run(
			test.name,
			func(t *testing.T) {
				t.Parallel()
				installer, commands, _ := newCaskInstaller()
				test.configure(commands)
				err := installer.installMacPackages(t.Context(), platform.Request{Extensive: true})
				if err == nil || !strings.Contains(err.Error(), "skipping cask upgrades") {
					t.Fatalf("expected cask upgrade skip, got %v", err)
				}

				if containsCommandCall(
					commands.runCalls,
					"brew",
					[]string{"upgrade", "--no-ask", "--cask", "--greedy", "app"},
				) ||
					!containsCommandCall(
						commands.runCalls,
						"brew",
						[]string{"upgrade", "--no-ask", "--formula", "tool"},
					) {
					t.Fatalf("expected only independent formula upgrades: %#v", commands.runCalls)
				}
			},
		)
	}
}

func TestInstallMacPackagesReportsIndependentFailures(t *testing.T) {
	t.Parallel()
	installer, commands, _ := newCaskInstaller()
	updateErr := errors.New("update failed")
	upgradeErr := errors.New("upgrade failed")
	commands.runErrs = map[string]error{
		commandKey("brew", "update", "--quiet"):                        updateErr,
		commandKey("brew", "upgrade", "--no-ask", "--formula", "tool"): upgradeErr,
	}
	err := installer.installMacPackages(t.Context(), platform.Request{Extensive: true})
	if !errors.Is(err, updateErr) || !errors.Is(err, upgradeErr) ||
		!containsCommandCall(
			commands.runCalls,
			"brew",
			[]string{"upgrade", "--no-ask", "--cask", "--greedy", "app"},
		) {
		t.Fatalf("got %v from %#v", err, commands.runCalls)
	}
}

func TestEnsureMacPatchSkipsWithoutSudo(t *testing.T) {
	t.Parallel()

	commands := &fakeCommands{}
	files := &fakeFiles{
		readFiles: map[string][]byte{
			"/etc/zprofile": []byte("plain"),
			"/etc/zshrc":    []byte("plain"),
		},
	}
	installer := &Installer{
		deps: Deps{
			Commands: commands,
			Files:    files,
			Env: fakeEnv{
				values: map[string]string{
					"DOTDOTFILES": "/repo",
				},
			},
			Catalog: fakeCatalog{
				macPatchConfig: &catalog.MacPatchConfig{
					Enabled:      true,
					PatchScript:  "/repo/bash/setup/platform/patch-etc-zsh.bash",
					ZProfilePath: "/etc/zprofile",
					ZshrcPath:    "/etc/zshrc",
					Sentinel:     "# patch",
				},
			},
			Paths: fakePaths{},
			Sudo:  fakeSudo{allowed: false},
		},
	}

	if err := installer.ensureMacPatchIfNeeded(context.Background(), nil); err != nil {
		t.Fatalf("ensureMacPatchIfNeeded() returned error: %v", err)
	}

	if len(commands.runCalls) != 0 {
		t.Fatalf("run calls = %#v, want none", commands.runCalls)
	}
}

func TestEnsureMacPatchSkipsWhenSentinelPresent(t *testing.T) {
	t.Parallel()

	commands := &fakeCommands{}
	files := &fakeFiles{
		readFiles: map[string][]byte{
			"/etc/zprofile": []byte("# patch"),
			"/etc/zshrc":    []byte("# patch"),
		},
	}
	installer := &Installer{
		deps: Deps{
			Commands: commands,
			Files:    files,
			Env: fakeEnv{
				values: map[string]string{
					"DOTDOTFILES": "/repo",
				},
			},
			Catalog: fakeCatalog{
				macPatchConfig: &catalog.MacPatchConfig{
					Enabled:      true,
					PatchScript:  "/repo/bash/setup/platform/patch-etc-zsh.bash",
					ZProfilePath: "/etc/zprofile",
					ZshrcPath:    "/etc/zshrc",
					Sentinel:     "# patch",
				},
			},
			Paths: fakePaths{},
			Sudo:  fakeSudo{allowed: true},
		},
	}

	if err := installer.ensureMacPatchIfNeeded(context.Background(), nil); err != nil {
		t.Fatalf("ensureMacPatchIfNeeded() returned error: %v", err)
	}

	if len(commands.runCalls) != 0 {
		t.Fatalf("run calls = %#v, want none", commands.runCalls)
	}
}

func commandKey(command string, args ...string) string {
	return strings.Join(append([]string{command}, args...), "\x00")
}
