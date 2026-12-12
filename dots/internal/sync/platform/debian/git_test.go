package debian

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"goodkind.io/.dotfiles/internal/sync/platform"
	"goodkind.io/.dotfiles/internal/sync/platform/toolchain"
	"goodkind.io/.dotfiles/internal/telemetry"
)

type failedRustDownload struct{ err error }

func (download failedRustDownload) DownloadToTempFile(
	context.Context,
	*telemetry.Logger,
	string,
) (string, error) {
	return "", download.err
}

func TestRustSetupFailureStopsGitBuild(t *testing.T) {
	t.Parallel()

	failure := errors.New("rustup unavailable")
	lookup := fakeCommandLookup{commands: map[string]bool{"apt-get": true}}
	commands := &fakeCommandRunner{}
	privileged := &fakePrivilegedRunner{}
	installer := &Installer{
		deps: Deps{Lookup: lookup, Commands: commands, Privileged: privileged},
		toolchain: toolchain.New(toolchain.Deps{
			Lookup:     lookup,
			Downloader: failedRustDownload{err: failure},
		}),
	}

	err := installer.installRustAndGit(
		t.Context(),
		platform.Host{Distribution: platform.DistributionUbuntu},
		nil,
	)
	if !errors.Is(err, failure) || len(commands.runCalls) != 0 || len(privileged.calls) != 0 {
		t.Fatalf(
			"expected Rust failure before building Git, got %v, commands %v, privileged %v",
			err,
			commands.runCalls,
			privileged.calls,
		)
	}
}

func TestGitBuildRequiresWorkingRustCommands(t *testing.T) {
	t.Parallel()

	for _, name := range []string{"cargo", "rustc"} {
		failure := errors.New("missing Rust toolchain")
		commands := &fakeCommandRunner{
			runErrs: map[string]error{debianCommandKey(name, "--version"): failure},
		}
		privileged := &fakePrivilegedRunner{}
		installer := &Installer{deps: Deps{Commands: commands, Privileged: privileged}}

		err := installer.installGitFromSource(t.Context(), nil, "", "")
		if !errors.Is(err, failure) || !strings.Contains(err.Error(), name) ||
			len(privileged.calls) != 0 {
			t.Fatalf(
				"expected %s failure before package changes, got %v and %v",
				name,
				err,
				privileged.calls,
			)
		}
	}
}

func TestGitInstallBuildsWithUserToolchain(t *testing.T) {
	t.Parallel()

	commands := &fakeCommandRunner{}
	privileged := &fakePrivilegedRunner{}
	installer := &Installer{deps: Deps{Commands: commands, Privileged: privileged}}
	if err := installer.compileAndInstallGitSource(t.Context(), nil, "/build/git"); err != nil {
		t.Fatal(err)
	}

	if len(commands.runCalls) != 1 || commands.runCalls[0].command != "make" ||
		!slices.Contains(commands.runCalls[0].args, "DESTDIR=/build/install") ||
		!slices.Contains(commands.runCalls[0].args, "install") {
		t.Fatalf("expected make to stage Git as the invoking user, got %v", commands.runCalls)
	}

	if len(privileged.calls) != 1 || privileged.calls[0].command != "cp" ||
		!slices.Contains(privileged.calls[0].args, "/build/install/usr/local/.") {
		t.Fatalf("expected only the staged files to require privileges, got %v", privileged.calls)
	}
}

func TestGitVersionMeetsMinimum(t *testing.T) {
	t.Parallel()

	tests := []struct {
		output string
		want   bool
	}{
		{output: "git version 2.56.1\n", want: true},
		{output: "git version 2.54.0", want: true},
		{output: "git version 3.0.0", want: true},
		{output: "git version 2.53.0", want: false},
		{output: "git version 2.47.3", want: false},
		{output: "git version 2.50.1 (Apple Git-155)", want: false},
		{output: "unexpected", want: false},
	}

	for _, test := range tests {
		if got := gitVersionMeetsMinimum(test.output); got != test.want {
			t.Fatalf("gitVersionMeetsMinimum(%q) = %v, want %v", test.output, got, test.want)
		}
	}
}

func TestEnsureMinimumGitVersionSkipsWhenAlreadyCurrent(t *testing.T) {
	t.Parallel()

	privileged := &fakePrivilegedRunner{}
	installer := &Installer{
		deps: Deps{
			Lookup: fakeCommandLookup{commands: map[string]bool{"apt-get": true}},
			Commands: &fakeCommandRunner{
				outputs: map[string]fakeCommandOutput{
					debianCommandKey("git", "--version"): {value: "git version 2.56.1\n"},
				},
			},
			Privileged: privileged,
		},
	}

	err := installer.ensureMinimumGitVersion(
		context.Background(),
		platform.Host{GOOS: platform.GOOSLinux, Distribution: platform.DistributionUbuntu},
		nil,
	)
	if err != nil {
		t.Fatalf("ensureMinimumGitVersion() returned error: %v", err)
	}

	if len(privileged.calls) != 0 {
		t.Fatalf("privileged calls = %#v, want none", privileged.calls)
	}
}

func TestInstallDebianBackportsGitWritesSourcesAndInstalls(t *testing.T) {
	t.Parallel()

	privileged := &fakePrivilegedRunner{}
	installer := &Installer{
		deps: Deps{
			Privileged: privileged,
			AptRepos:   fakeAptRepos{codename: "trixie"},
		},
	}

	if err := installer.installDebianBackportsGit(context.Background(), nil); err != nil {
		t.Fatalf("installDebianBackportsGit() returned error: %v", err)
	}

	gotSources := privileged.installed[debianBackportsSourcesPath]
	if !strings.Contains(gotSources, "Suites: trixie-backports") {
		t.Fatalf("backports sources = %q, want trixie-backports suite", gotSources)
	}

	if !debianContainsCommand(
		privileged.calls,
		"apt-get",
		[]string{"install", "-y", "-qq", "-t", "trixie-backports", "git"},
	) {
		t.Fatalf("privileged calls = %#v, want trixie-backports git install", privileged.calls)
	}
}

func TestDownloadAndVerifyTarballChecksDigest(t *testing.T) {
	t.Parallel()

	payload := []byte("git-tarball-payload")
	sum := sha256.Sum256(payload)
	wantDigest := hex.EncodeToString(sum[:])

	server := httptest.NewServer(
		http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write(payload)
		}),
	)
	defer server.Close()

	dest := filepath.Join(t.TempDir(), "git.tar.xz")
	if err := downloadAndVerifyTarball(
		context.Background(),
		server.URL,
		wantDigest,
		dest,
	); err != nil {
		t.Fatalf("downloadAndVerifyTarball() returned error: %v", err)
	}

	badDest := filepath.Join(t.TempDir(), "git-bad.tar.xz")
	err := downloadAndVerifyTarball(context.Background(), server.URL, "0000", badDest)
	if !errors.Is(err, errGitTarballChecksum) {
		t.Fatalf("downloadAndVerifyTarball() error = %v, want %v", err, errGitTarballChecksum)
	}
}
