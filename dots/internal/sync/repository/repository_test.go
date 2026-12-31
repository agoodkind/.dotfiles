package repository

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/go-git/go-git/v5/plumbing/format/index"
	"goodkind.io/.dotfiles/internal/telemetry"
	"goodkind.io/.dotfiles/internal/version"
	"goodkind.io/go-makefile/selfupdate"
)

// TestMain hides the global and system git config from the test repositories.
// The global config enables the developer's git hooks.
func TestMain(m *testing.M) {
	if err := os.Setenv("GIT_CONFIG_GLOBAL", os.DevNull); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}

	if err := os.Setenv("GIT_CONFIG_NOSYSTEM", "1"); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}

	os.Exit(m.Run())
}

func TestUpdateGitRepoSyncRequiresSkipGitForDetachedHead(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not available")
	}

	repoRoot := t.TempDir()
	runGit(t, repoRoot, "init")
	hooksDirectory := filepath.Join(repoRoot, ".git", "hooks-disabled")
	if err := os.MkdirAll(hooksDirectory, 0o755); err != nil {
		t.Fatalf("creating hooks directory: %v", err)
	}

	runGit(t, repoRoot, "config", "core.hooksPath", hooksDirectory)
	runGit(t, repoRoot, "config", "user.name", "Smoke Test")
	runGit(t, repoRoot, "config", "user.email", "smoke@example.invalid")
	runGit(t, repoRoot, "config", "commit.gpgsign", "false")

	readmePath := filepath.Join(repoRoot, "README.md")
	if err := os.WriteFile(readmePath, []byte("smoke\n"), 0o644); err != nil {
		t.Fatalf("writing README.md: %v", err)
	}

	runGit(t, repoRoot, "add", "README.md")
	runGit(t, repoRoot, "commit", "-m", "Initial commit")

	headSHA := strings.TrimSpace(runGitOutput(t, repoRoot, "rev-parse", "HEAD"))
	runGit(t, repoRoot, "checkout", "--detach", headSHA)
	t.Setenv("DOTDOTFILES", repoRoot)

	_, err := UpdateGitRepoSync(context.Background(), false, nil)
	if err == nil {
		t.Fatal("UpdateGitRepoSync(skipGit=false) returned nil, want detached HEAD error")
	}

	if !strings.Contains(err.Error(), "detached HEAD") {
		t.Fatalf("UpdateGitRepoSync(skipGit=false) error = %v, want detached HEAD", err)
	}

	if _, err := UpdateGitRepoSync(context.Background(), true, nil); err != nil {
		t.Fatalf("UpdateGitRepoSync(skipGit=true) returned error: %v", err)
	}
}

func runGit(t *testing.T, repoRoot string, args ...string) {
	t.Helper()
	output := runGitOutput(t, repoRoot, args...)
	_ = output
}

func runGitOutput(t *testing.T, repoRoot string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", repoRoot}, args...)...)
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s failed: %v\n%s", strings.Join(args, " "), err, output)
	}

	return string(output)
}

func configureTestRepository(t *testing.T, repository string) {
	t.Helper()
	hooksDirectory := filepath.Join(repository, ".git", "hooks-disabled")
	if err := os.MkdirAll(hooksDirectory, 0o755); err != nil {
		t.Fatalf("creating hooks directory: %v", err)
	}

	runGit(t, repository, "config", "core.hooksPath", hooksDirectory)
	runGit(t, repository, "config", "user.name", "Smoke Test")
	runGit(t, repository, "config", "user.email", "smoke@example.invalid")
	runGit(t, repository, "config", "commit.gpgsign", "false")
}

func createParentFixture(t *testing.T) string {
	t.Helper()
	original := version.Version
	t.Cleanup(func() { version.Version = original })
	version.Version = "202612260000-1-abcdef0"
	t.Setenv("DOTS_BINARY", filepath.Join(t.TempDir(), "installed dots"))
	t.Setenv("DOTDOTFILES", "")
	parent := filepath.Join(t.TempDir(), "parent")
	if err := os.MkdirAll(parent, 0o755); err != nil {
		t.Fatalf("creating parent repository: %v", err)
	}

	runGit(t, parent, "init", "--initial-branch=main")
	configureTestRepository(t, parent)
	writeTestFile(t, filepath.Join(parent, "tracked.txt"), "committed\n")
	runGit(t, parent, "add", "tracked.txt")
	runGit(t, parent, "commit", "-m", "Add tracked file")

	return parent
}

func newTestLogger(t *testing.T) *telemetry.Logger {
	t.Helper()
	logger, err := telemetry.NewLogger(filepath.Join(t.TempDir(), "test.log"))
	if err != nil {
		t.Fatalf("creating logger: %v", err)
	}

	t.Cleanup(func() {
		if err := logger.Close(); err != nil {
			t.Errorf("closing logger: %v", err)
		}
	})

	return logger
}

const releaseTag = "202612270000-1-abcdef0"

func stageRelease(
	_ context.Context,
	request selfupdate.InstallReleaseBinariesOptions,
) ([]selfupdate.InstallReleaseBinaryResult, error) {
	return nil, os.WriteFile(
		filepath.Join(request.BinDir, "dots"),
		[]byte(request.Options[0].ExpectedCommit),
		0o700,
	)
}

func updateRepoForTest(t *testing.T, repository string, logger *telemetry.Logger, wantPulled bool) {
	t.Helper()
	pulled, _, revision, err := updateRepo(t.Context(), repository, logger, stageRelease)
	if err != nil {
		t.Fatalf("UpdateRepo: %v", err)
	}

	if head := strings.TrimSpace(
		runGitOutput(t, repository, "rev-parse", "HEAD"),
	); revision != head {
		t.Fatalf("UpdateRepo returned %q, want HEAD %q", revision, head)
	}

	if pulled != wantPulled {
		t.Fatalf("UpdateRepo pulled = %t, want %t", pulled, wantPulled)
	}

	if got, err := os.ReadFile(os.Getenv("DOTS_BINARY")); err != nil || string(got) != revision {
		t.Fatalf("installed binary revision = %q, want %q, error %v", got, revision, err)
	}
}

func writeTestFile(t *testing.T, path string, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestUpdateRepoOnlyAppliesVerifiedReleases(t *testing.T) {
	parent := createParentFixture(t)
	consumer := filepath.Join(t.TempDir(), "consumer")
	runGit(t, parent, "clone", "--depth=1", "--no-tags", "file://"+parent, consumer)
	runGit(t, consumer, "config", "extensions.worktreeConfig", "true")
	logger := newTestLogger(t)
	before := runGitOutput(t, consumer, "rev-parse", "HEAD")
	writeTestFile(t, os.Getenv("DOTS_BINARY"), "old")

	runGit(t, parent, "commit", "--allow-empty", "-m", "Publish release")
	released := runGitOutput(t, parent, "rev-parse", "HEAD")
	runGit(t, parent, "tag", releaseTag)
	runGit(t, parent, "commit", "--allow-empty", "-m", "Start another release")
	runGit(t, parent, "tag", "unrelated")

	downloadErr := errors.New("download failed")
	failDownload := func(
		_ context.Context,
		request selfupdate.InstallReleaseBinariesOptions,
	) ([]selfupdate.InstallReleaseBinaryResult, error) {
		option := request.Options[0]
		if request.Version != "" || request.Channel != selfupdate.ReleaseChannelRolling ||
			option.ExpectedCommit != strings.TrimSpace(released) ||
			option.Config.DarwinImage != "dots" ||
			option.Config.ValidateMatch != "dots "+releaseTag {
			t.Fatalf("wrong release request: %+v", request)
		}

		return nil, downloadErr
	}

	_, _, _, err := updateRepo(t.Context(), consumer, logger, failDownload)
	if !errors.Is(err, downloadErr) || runGitOutput(t, consumer, "rev-parse", "HEAD") != before {
		t.Fatalf("expected failed download to preserve the checkout, got %v", err)
	}

	if got, err := os.ReadFile(os.Getenv("DOTS_BINARY")); err != nil || string(got) != "old" {
		t.Fatalf("failed download replaced the binary: %q, %v", got, err)
	}

	updateRepoForTest(t, consumer, logger, true)
	if got := runGitOutput(t, consumer, "rev-parse", "HEAD"); got != released {
		t.Fatalf("updater applied %q, want published revision %q", got, released)
	}

	runGit(t, consumer, "merge", "--ff-only", "origin/main")
	_, _, _, err = updateRepo(t.Context(), consumer, logger, failDownload)
	if !errors.Is(err, ErrReleasePending) {
		t.Fatalf("expected to defer a manually advanced checkout, got %v", err)
	}

	runGit(t, parent, "tag", "202612270001-2-abcdef1")
	runGit(t, consumer, "config", "--worktree", "user.name", "Release Test")
	updateRepoForTest(t, consumer, logger, false)
}

func TestSyncPreservesDevelopmentBuild(t *testing.T) {
	parent := createParentFixture(t)
	consumer := filepath.Join(t.TempDir(), "consumer")
	runGit(t, parent, "clone", parent, consumer)
	before := runGitOutput(t, consumer, "rev-parse", "HEAD")
	runGit(t, parent, "commit", "--allow-empty", "-m", "Publish release")
	runGit(t, parent, "tag", releaseTag)
	logger := newTestLogger(t)
	binary := os.Getenv("DOTS_BINARY")
	writeTestFile(t, binary, "development")

	for _, local := range []string{"dev", "dev-" + releaseTag, releaseTag + "-dirty"} {
		version.Version = local
		_, _, _, err := updateRepo(t.Context(), consumer, logger, stageRelease)
		if !errors.Is(err, errDevelopmentBuild) {
			t.Fatalf("sync with %s: expected development build refusal, got %v", local, err)
		}

		if data, err := os.ReadFile(binary); err != nil || string(data) != "development" {
			t.Fatalf("sync replaced %s: %q, %v", local, data, err)
		}

		if runGitOutput(t, consumer, "rev-parse", "HEAD") != before {
			t.Fatalf("sync advanced the checkout for %s", local)
		}
	}
}

func TestCheckoutIndexChecksum(t *testing.T) {
	root := createParentFixture(t)
	repo, err := OpenCheckout(root)
	if err != nil {
		t.Fatal(err)
	}

	path := filepath.Join(root, ".git", "index")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	const trailerSize = 20
	clear(data[len(data)-trailerSize:])
	writeTestFile(t, path, string(data))
	staged, err := repo.Storer.Index()
	if err != nil || len(staged.Entries) != 1 || staged.Entries[0].Name != "tracked.txt" {
		t.Fatalf("reading the index without a checksum: %v, %v", staged, err)
	}

	data[len(data)-1] = 1
	writeTestFile(t, path, string(data))
	if _, err := repo.Storer.Index(); !errors.Is(err, index.ErrInvalidChecksum) {
		t.Fatalf("expected a checksum error, got %v", err)
	}
}

func TestUpdateRepoWarnsAboutUnpushedCommits(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("DOTFILES_BACKGROUND_DISPATCH", "1")
	t.Setenv("DOTDOTFILES", "")
	parent := createParentFixture(t)
	consumer := filepath.Join(t.TempDir(), "consumer")
	runGit(t, parent, "clone", parent, consumer)
	configureTestRepository(t, consumer)
	logger := newTestLogger(t)
	notifications := filepath.Join(home, ".cache", "dotfiles", "notifications")

	for _, count := range []string{"1 commit", "2 commits"} {
		runGit(t, consumer, "commit", "--allow-empty", "-m", "Local change")
		head := runGitOutput(t, consumer, "rev-parse", "HEAD")
		_, _, _, err := UpdateRepo(t.Context(), consumer, logger)
		if !errors.Is(err, ErrReleasePending) {
			t.Fatalf("expected to defer unpushed commits, got %v", err)
		}

		if got := runGitOutput(t, consumer, "rev-parse", "HEAD"); got != head {
			t.Fatalf("updater changed local HEAD from %q to %q", head, got)
		}

		data, err := os.ReadFile(notifications)
		if err != nil {
			t.Fatal(err)
		}

		notice := string(data)
		if strings.Count(notice, "|warn|") != 1 ||
			!strings.Contains(notice, count+" ahead of origin/main") {
			t.Fatalf("expected one warning for %s, got %q", count, notice)
		}

		if err := os.Remove(notifications); err != nil {
			t.Fatal(err)
		}
	}

	runGit(t, parent, "commit", "--allow-empty", "-m", "Remote change")
	if _, _, _, err := UpdateRepo(t.Context(), consumer, logger); !errors.Is(err, errDiverged) {
		t.Fatalf("expected divergence after the remote advanced, got %v", err)
	}
}

func TestUpdateRepoPreservesStagedParentChangesDuringFastForward(t *testing.T) {
	parent := createParentFixture(t)
	writeTestFile(t, filepath.Join(parent, "local.txt"), "base\n")
	runGit(t, parent, "add", "local.txt")
	runGit(t, parent, "commit", "-m", "Add local file")
	remote := filepath.Join(t.TempDir(), "parent.git")
	runGit(t, parent, "clone", "--bare", parent, remote)
	runGit(t, parent, "remote", "add", "origin", remote)
	consumer := filepath.Join(t.TempDir(), "consumer")
	runGit(t, parent, "clone", remote, consumer)
	configureTestRepository(t, consumer)
	logger := newTestLogger(t)
	writeTestFile(t, filepath.Join(consumer, "local.txt"), "staged work\n")
	runGit(t, consumer, "add", "local.txt")
	before := runGitOutput(t, consumer, "diff", "--cached")
	writeTestFile(t, filepath.Join(parent, "upstream.txt"), "upstream\n")
	runGit(t, parent, "add", "upstream.txt")
	runGit(t, parent, "commit", "-m", "Add upstream")
	runGit(t, parent, "tag", releaseTag)
	runGit(t, parent, "push", "origin", "main", releaseTag)
	updateRepoForTest(t, consumer, logger, true)
	after := runGitOutput(t, consumer, "diff", "--cached")
	if strings.TrimSpace(before) != strings.TrimSpace(after) {
		t.Fatalf("staged work lost index state: before=%q after=%q", before, after)
	}
}

func TestUpdateRepoKeepsDraftInPlaceUntilCollisionResolved(t *testing.T) {
	parent := createParentFixture(t)
	consumer := filepath.Join(t.TempDir(), "consumer")
	runGit(t, parent, "clone", parent, consumer)
	configureTestRepository(t, consumer)
	runGit(t, consumer, "config", "merge.autoStash", "true")
	logger := newTestLogger(t)

	draft := filepath.Join(consumer, "draft.txt")
	writeTestFile(t, draft, "local draft\n")
	tracked := filepath.Join(consumer, "tracked.txt")
	writeTestFile(t, tracked, "staged edit\n")
	runGit(t, consumer, "add", "tracked.txt")
	writeTestFile(t, tracked, "unstaged edit\n")
	head := runGitOutput(t, consumer, "rev-parse", "HEAD")

	writeTestFile(t, filepath.Join(parent, "draft.txt"), "incoming\n")
	runGit(t, parent, "add", "draft.txt")
	runGit(t, parent, "commit", "-m", "Add upstream draft")
	runGit(t, parent, "tag", releaseTag)
	writeTestFile(t, os.Getenv("DOTS_BINARY"), "old")

	for range 2 {
		if _, _, _, err := updateRepo(t.Context(), consumer, logger, stageRelease); err == nil {
			t.Fatal("expected the untracked draft to block the fast-forward")
		}

		if got, err := os.ReadFile(os.Getenv("DOTS_BINARY")); err != nil || string(got) != "old" {
			t.Fatalf("blocked fast-forward replaced the binary: %q, %v", got, err)
		}

		if got := runGitOutput(t, consumer, "rev-parse", "HEAD"); got != head {
			t.Fatalf("fast-forward changed HEAD from %q to %q", head, got)
		}

		if data, err := os.ReadFile(draft); err != nil || string(data) != "local draft\n" {
			t.Fatalf("local draft = %q, error %v", data, err)
		}

		if stash := runGitOutput(t, consumer, "stash", "list"); stash != "" {
			t.Fatalf("unexpected stash: %s", stash)
		}
	}

	if err := os.Rename(draft, filepath.Join(consumer, "saved.txt")); err != nil {
		t.Fatal(err)
	}

	updateRepoForTest(t, consumer, logger, true)
	if got := runGitOutput(t, consumer, "show", ":tracked.txt"); got != "staged edit\n" {
		t.Fatalf("staged content = %q", got)
	}

	if data, err := os.ReadFile(tracked); err != nil || string(data) != "unstaged edit\n" {
		t.Fatalf("working copy = %q, error %v", data, err)
	}
}

func TestUpdateRepoPreservesIgnoredParentFile(t *testing.T) {
	parent := createParentFixture(t)
	writeTestFile(t, filepath.Join(parent, ".gitignore"), "ignored.txt\n")
	runGit(t, parent, "add", ".gitignore")
	runGit(t, parent, "commit", "-m", "Ignore local parent file")
	remote := filepath.Join(t.TempDir(), "parent.git")
	runGit(t, parent, "clone", "--bare", parent, remote)
	runGit(t, parent, "remote", "add", "origin", remote)
	consumer := filepath.Join(t.TempDir(), "consumer")
	runGit(t, parent, "clone", remote, consumer)
	configureTestRepository(t, consumer)
	logger := newTestLogger(t)
	local := filepath.Join(consumer, "ignored.txt")
	writeTestFile(t, local, "unique local parent file\n")
	writeTestFile(t, filepath.Join(parent, "ignored.txt"), "tracked upstream\n")
	runGit(t, parent, "add", "--force", "ignored.txt")
	runGit(t, parent, "commit", "-m", "Track ignored parent file")
	runGit(t, parent, "tag", releaseTag)
	runGit(t, parent, "push", "origin", "main", releaseTag)
	_, _, _, updateErr := updateRepo(t.Context(), consumer, logger, stageRelease)
	if updateErr == nil || !strings.Contains(updateErr.Error(), "fast-forward merge failed") {
		t.Fatalf("want local ignored file collision error, got %v", updateErr)
	}

	content, err := os.ReadFile(local)
	if err != nil || string(content) != "unique local parent file\n" {
		t.Fatalf("ignored parent file overwritten: %q err=%v", content, err)
	}
}
