package tools

import (
	"bytes"
	"compress/gzip"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"goodkind.io/.dotfiles/internal/catalog"
)

type releaseTransport func(*http.Request) (*http.Response, error)

func (transport releaseTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	return transport(req)
}

func TestGitHubUpgradeFetchesOneRelease(t *testing.T) {
	home, logger := isolatedTools(t)
	if err := os.Symlink(filepath.Join(home, "cargo"), filepath.Join(home, "example")); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(home, "version"), []byte("1.0.0"), 0o600); err != nil {
		t.Fatal(err)
	}

	t.Setenv("GITHUB_TOKEN", t.Name())
	tool := catalog.ToolDeclaration{
		ID:            "example",
		Bin:           "example",
		Repo:          "example/example",
		InstallMethod: "github-release",
		OSDarwin:      "unknown-linux-musl",
		OSLinux:       "unknown-linux-musl",
		ArchAMD64:     "aarch64",
		ArchARM64:     "aarch64",
		ArchiveExt:    ".tar.gz",
	}
	original := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = original })
	metadataRequests := 0
	download := errors.New("requested the correct archive")
	http.DefaultTransport = releaseTransport(func(req *http.Request) (*http.Response, error) {
		if req.URL.String() == "https://example.invalid/linux.tar.gz" {
			return nil, download
		}

		if req.URL.Host != "api.github.com" ||
			req.Header.Get("Authorization") != "Bearer "+t.Name() {
			return nil, errors.New("expected an authenticated GitHub request")
		}

		metadataRequests++

		return &http.Response{
			StatusCode: http.StatusOK,
			Body: io.NopCloser(
				strings.NewReader(
					`{"tag_name":"v2.0.0","assets":[
				{"name":"example-aarch64-linux-android.tar.gz","browser_download_url":"https://example.invalid/android.tar.gz"},
				{"name":"example-aarch64-unknown-linux-musl.tar.gz","browser_download_url":"https://example.invalid/linux.tar.gz"}
			]}`,
				),
			),
		}, nil
	})

	err := installCustomTool(t.Context(), tool, true, logger)
	if !errors.Is(err, download) || metadataRequests != 1 {
		t.Fatalf("release requests = %d, download error = %v", metadataRequests, err)
	}
}

func TestCorruptGzipPreservesInstalledTool(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "example")
	if err := os.WriteFile(target, []byte("original"), 0o755); err != nil {
		t.Fatal(err)
	}

	var archive bytes.Buffer
	writer := gzip.NewWriter(&archive)
	if _, err := writer.Write([]byte("replacement")); err != nil {
		t.Fatal(err)
	}

	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}

	archive.Truncate(archive.Len() - 1)
	source := filepath.Join(dir, "example.gz")
	if err := os.WriteFile(source, archive.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := decompressGzipBinary(source, target); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("expected a truncated archive error, got %v", err)
	}

	got, err := os.ReadFile(target)
	if err != nil || string(got) != "original" {
		t.Fatalf("installed tool contains %q after a failed upgrade, error %v", got, err)
	}
}

func TestInstallManPages(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	dir := t.TempDir()
	source := filepath.Join(dir, "man", "man1")
	if err := os.MkdirAll(source, 0o755); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(
		filepath.Join(source, "example.1"),
		[]byte("manual"),
		0o644,
	); err != nil {
		t.Fatal(err)
	}

	if err := installManPages(dir); err != nil {
		t.Fatal(err)
	}

	got, err := os.ReadFile(filepath.Join(home, ".local", "share", "man", "man1", "example.1"))
	if err != nil || string(got) != "manual" {
		t.Fatalf("installed manual contains %q, error %v", got, err)
	}
}
