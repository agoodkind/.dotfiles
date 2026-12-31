package install

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/object"

	"goodkind.io/.dotfiles/internal/sync/workspace"
	"goodkind.io/.dotfiles/internal/version"
)

func TestArchiveRepository(t *testing.T) {
	origin := t.TempDir()
	main := plumbing.NewBranchReferenceName("main")
	var options git.PlainInitOptions
	options.DefaultBranch = main
	source, err := git.PlainInitWithOptions(origin, &options)
	if err != nil {
		t.Fatal(err)
	}

	worktree, err := source.Worktree()
	if err != nil {
		t.Fatal(err)
	}

	write := func(root, contents string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(root, "config"), []byte(contents), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	commit := func(contents string) plumbing.Hash {
		t.Helper()
		write(origin, contents)
		if _, err := worktree.Add("config"); err != nil {
			t.Fatal(err)
		}

		hash, err := worktree.Commit(
			contents,
			&git.CommitOptions{
				Author: &object.Signature{Name: "Test", Email: "test@example.invalid"},
			},
		)
		if err != nil {
			t.Fatal(err)
		}

		return hash
	}

	released := commit("release")
	const tag = "202612270000-1-abcdef0"
	if _, err := source.CreateTag(tag, released, nil); err != nil {
		t.Fatal(err)
	}

	latest := commit("unpublished")
	oldVersion, oldCommit := version.Version, version.Commit
	t.Cleanup(func() { version.Version, version.Commit = oldVersion, oldCommit })
	version.Version, version.Commit = tag, latest.String()
	root := t.TempDir()
	t.Setenv("DOTDOTFILES", root)
	write(root, "local changes")
	hooks := filepath.Join(root, ".githooks")
	if err := os.Mkdir(hooks, 0o755); err != nil {
		t.Fatal(err)
	}

	write(hooks, "hook")
	if err := workspace.SyncGitHooks(t.Context(), root, nil); err != nil {
		t.Fatal(err)
	}

	err = ensureManagedRepository(t.Context(), true, origin)
	if err != nil || managedRepositoryExists() {
		t.Fatalf("offline setup changed the archive: %v", err)
	}

	err = ensureManagedRepository(t.Context(), false, origin)
	if !errors.Is(err, errReleaseMismatch) || managedRepositoryExists() {
		t.Fatalf("expected a failed install without Git metadata, got %v", err)
	}

	version.Commit = released.String()[:7]
	if err := ensureManagedRepository(t.Context(), false, origin); err != nil {
		t.Fatal(err)
	}

	if err := ensureManagedRepository(t.Context(), false, ""); err != nil {
		t.Fatalf("existing checkout should skip cloning: %v", err)
	}

	if err := workspace.SyncGitHooks(t.Context(), root, nil); err != nil {
		t.Fatal(err)
	}

	hook := filepath.Join(root, ".git", "hooks", "config")
	if target, err := os.Readlink(hook); err != nil || target != filepath.Join(hooks, "config") {
		t.Fatalf("expected hook in the checkout, got %q, %v", target, err)
	}

	repo, err := git.PlainOpen(root)
	if err != nil {
		t.Fatal(err)
	}

	head, err := repo.Head()
	if err != nil || head.Name() != main || head.Hash() != released {
		t.Fatalf("expected main at release, got %v, %v", head, err)
	}

	branch, err := repo.Branch("main")
	if err != nil || branch.Remote != "origin" || branch.Merge != main {
		t.Fatalf("expected main to track origin/main, got %v, %v", branch, err)
	}

	worktree, err = repo.Worktree()
	if err != nil {
		t.Fatal(err)
	}

	status, err := worktree.Status()
	if err != nil || status.File("config").Staging != git.Unmodified ||
		status.File("config").Worktree != git.Modified {
		t.Fatalf("expected the local edit to remain unstaged, got %v, %v", status, err)
	}
}
