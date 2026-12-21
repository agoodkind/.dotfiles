package githook

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func TestHumanCheckoutFeatureOnPrimaryIsAllowed(t *testing.T) {
	repo := newSeededRepo(t)
	enableGlobalHooks(t, repo)
	mustGit(t, repo, "switch", "-c", "feature")
	assertGitOutput(t, repo, "feature", "branch", "--show-current")
}

func TestCursorCheckoutOnPrimaryUsesRemoteDefault(t *testing.T) {
	repo := newSeededRepo(t)
	bare := t.TempDir()
	mustGit(t, bare, "init", "--bare", "--initial-branch=trunk")
	mustGit(t, repo, "branch", "trunk")
	mustGit(t, repo, "remote", "add", "origin", bare)
	mustGit(t, repo, "push", "origin", "trunk")
	mustGit(t, repo, "remote", "set-head", "origin", "trunk")
	mustGit(t, repo, "switch", "-c", "feature")

	enableGlobalHooks(t, repo)
	t.Setenv("CURSOR_AGENT", "1")
	assertGitRefusal(t, repo, msgLeaveDefault, "switch", "main")
	assertGitOutput(t, repo, "feature", "branch", "--show-current")
	mustGit(t, repo, "switch", "trunk")
	assertGitRefusal(t, repo, msgLeaveDefault, "switch", "feature")
	assertGitOutput(t, repo, "trunk", "branch", "--show-current")
}

func TestClaudeCommitFetchAndResetToOriginMainAreAllowed(t *testing.T) {
	root := newGitFixture(t)
	origin := newOriginRepo(t, root, "upstream")
	repo := filepath.Join(root, "clone")
	mustGit(t, root, "clone", origin.bare, repo)
	remoteHead := commitToOrigin(t, origin.work, "remote change")

	enableAgentPolicy(t, root)
	mustGit(t, repo, "commit", "--allow-empty", "-m", "local change")
	assertGitOutput(t, repo, "local change", "log", "-1", "--format=%s")
	mustGit(t, repo, "fetch", "origin")
	mustGit(t, repo, "reset", "--hard", "origin/main")
	assertGitOutput(t, repo, remoteHead, "rev-parse", "HEAD")
	assertGitOutput(t, repo, "main", "branch", "--show-current")
}

func TestCursorCanAddWorktreeButCannotSwitchItToDefault(t *testing.T) {
	repo := newSeededRepo(t)
	mustGit(t, repo, "switch", "-c", "existing-feature")
	before := gitOutputForTest(t, repo, "rev-parse", "HEAD")
	linked := filepath.Join(filepath.Dir(repo), "linked")
	enableGlobalHooks(t, repo)
	t.Setenv("CURSOR_AGENT", "1")

	mustGit(t, repo, "worktree", "add", "-b", "linked-feature", linked)
	assertGitOutput(t, repo, "existing-feature", "branch", "--show-current")
	assertGitOutput(t, linked, "linked-feature", "branch", "--show-current")
	assertGitOutput(t, linked, before, "rev-parse", "HEAD")
	assertGitRefusal(t, linked, msgLinkedDefault, "switch", "main")
	assertGitOutput(t, linked, "linked-feature", "branch", "--show-current")
}

func TestWorktreeInsideItsOwnRepositoryIsRefused(t *testing.T) {
	repo := newSeededRepo(t)
	root := filepath.Dir(repo)
	enableGlobalHooks(t, repo)
	mustGit(t, repo, "config", "--global", "--unset", protectedBranchPathKey)
	mustGit(t, repo, "config", "core.hooksPath", filepath.Join(root, "missing-hooks"))

	for _, folder := range []string{".claude", "other"} {
		nested := filepath.Join(repo, folder, "nested")
		assertGitRefusal(t, repo, msgNestedWorktree, "worktree", "add", "-b", "nested", nested)
		assertWorktreeRemoved(t, repo, nested)
		assertGitOutput(t, repo, "main", "branch", "--format=%(refname:short)")
	}

	linked := filepath.Join(root, "linked")
	mustGit(t, repo, "worktree", "add", "-b", "feature", linked)

	for _, scenario := range [][2]string{
		{linked, filepath.Join(linked, "nested")},
		{linked, filepath.Join(repo, "nested")},
		{repo, filepath.Join(linked, "nested")},
	} {
		assertGitRefusal(
			t,
			scenario[0],
			msgNestedWorktree,
			"worktree",
			"add",
			"--detach",
			scenario[1],
		)
	}
}

func TestRefusedWorktreeDeletesOnlyFoldersItCreated(t *testing.T) {
	repo := newSeededRepo(t)
	enableGlobalHooks(t, repo)

	for _, scenario := range []struct {
		name     string
		existing string
		removed  string
	}{
		{"none exist", "", "outer"},
		{"outer exists", "outer", "outer/inner"},
		{"both exist", "outer/inner", "outer/inner/nested"},
	} {
		t.Run(
			scenario.name,
			func(t *testing.T) {
				folder := filepath.Join(repo, strings.ReplaceAll(scenario.name, " ", "-"))
				if err := os.MkdirAll(filepath.Join(folder, scenario.existing), 0o700); err != nil {
					t.Fatal(err)
				}

				nested := filepath.Join(folder, "outer", "inner", "nested")
				assertGitRefusal(t, repo, msgNestedWorktree, "worktree", "add", "--detach", nested)

				if _, err := os.Stat(filepath.Join(folder, scenario.existing)); err != nil {
					t.Fatalf("existing folder: %v", err)
				}

				removed := filepath.Join(folder, scenario.removed)
				_, err := os.Stat(removed)
				if runtime.GOOS == "darwin" && !os.IsNotExist(err) {
					t.Fatalf("stat %s = %v, want it removed", scenario.removed, err)
				}
			},
		)
	}
}

func TestWorktreeInsideAnotherRepositoryIsAllowed(t *testing.T) {
	repo := newSeededRepo(t)
	root := filepath.Dir(repo)
	other := filepath.Join(root, "other")
	mustGit(t, root, "init", "--quiet", other)
	enableGlobalHooks(t, repo)

	linked := filepath.Join(other, ".claude", "linked")
	mustGit(t, repo, "worktree", "add", "-b", "feature", linked)
	assertGitOutput(t, linked, "feature", "branch", "--show-current")
}

func TestWorktreeBesideBareRepositoryIsAllowed(t *testing.T) {
	repo := newSeededRepo(t)
	project := filepath.Join(filepath.Dir(repo), "project")
	mustGit(t, repo, "clone", "--quiet", "--bare", repo, filepath.Join(project, ".bare"))
	writeTestFile(t, filepath.Join(project, ".git"), "gitdir: ./.bare\n")
	enableGlobalHooks(t, repo)

	linked := filepath.Join(project, "feature")
	mustGit(t, project, "worktree", "add", "-b", "feature", linked)
	assertGitOutput(t, linked, "feature", "branch", "--show-current")
	assertGitRefusal(
		t,
		project,
		msgNestedWorktree,
		"worktree",
		"add",
		"--detach",
		filepath.Join(linked, "nested"),
	)
}

func TestClaudeWorksDirectlyInAllowedRepository(t *testing.T) {
	repo := newSeededRepo(t)
	restrictTemporaryDir(t, filepath.Dir(repo))
	enableGlobalHooks(t, repo)
	t.Setenv("CLAUDECODE", "1")
	mustGit(t, repo, "config", "--global", directWorkPathKey, repo)

	mustGit(t, repo, "switch", "-c", "direct-feature")
	mustGit(t, repo, "switch", "main")

	linked := filepath.Join(filepath.Dir(repo), "linked")
	mustGit(t, repo, "worktree", "add", "-b", "feature", linked)
	assertGitOutput(t, linked, "feature", "branch", "--show-current")
}

func TestClaudeCommitsToProtectedMainOnlyInAllowedRepository(t *testing.T) {
	repo := newSeededRepo(t)
	mustGit(t, repo, "remote", "add", "origin", "https://github.com/example/project.git")

	fakeGitHub, err := filepath.Abs(filepath.Join("testdata", "protected-gh.sh"))
	if err != nil {
		t.Fatal(err)
	}

	bin := t.TempDir()
	if err := os.Symlink(fakeGitHub, filepath.Join(bin, "gh")); err != nil {
		t.Fatal(err)
	}

	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	enableGlobalHooks(t, repo)
	enableNativePreCommit(t, repo, "gh")
	t.Setenv("CLAUDECODE", "1")

	commit := []string{"commit", "--allow-empty", "-m", "direct change"}
	assertGitRefusal(t, repo, "commit blocked on protected branch", commit...)
	mustGit(t, repo, "config", "--global", directWorkPathKey, repo)
	mustGit(t, repo, commit...)
	assertGitOutput(t, repo, "direct change", "log", "-1", "--format=%s", "main")
}

func restrictTemporaryDir(t *testing.T, root string) string {
	t.Helper()

	for _, temporaryRoot := range fixedTemporaryRoots {
		if pathWithin(root, temporaryRoot) {
			t.Skipf("the test fixture %s is inside %s", root, temporaryRoot)
		}
	}

	temporaryDir := filepath.Join(root, "tmp")
	if err := os.Mkdir(temporaryDir, 0o700); err != nil {
		t.Fatal(err)
	}

	t.Setenv("TMPDIR", temporaryDir)

	return temporaryDir
}

func assertWorktreeRemoved(t *testing.T, repo string, linked string) {
	t.Helper()

	if _, err := os.Stat(linked); !os.IsNotExist(err) {
		t.Fatalf("stat %s = %v, want the refused worktree removed", linked, err)
	}

	worktrees := gitOutputForTest(t, repo, "worktree", "list", "--porcelain")
	if strings.Count(worktrees, "worktree ") != 1 {
		t.Fatalf("git worktree list = %q, want only the primary checkout", worktrees)
	}
}

func TestClaudeWorktreeOutsideTemporaryDirIsAlwaysRefused(t *testing.T) {
	repo := newSeededRepo(t)
	root := filepath.Dir(repo)
	temporaryDir := restrictTemporaryDir(t, root)
	linked := filepath.Join(root, "linked")

	enableGlobalHooks(t, repo)
	t.Setenv("CLAUDECODE", "1")

	temporaryPath := filepath.Join(temporaryDir, "linked")
	refusal := fmt.Sprintf(msgWorktreeOutsideTemporaryDir, temporaryDir) + "\n" + fmt.Sprintf(
		hintTemporaryWorktree,
		temporaryPath,
	)

	for range 2 {
		assertGitRefusal(t, repo, refusal, "worktree", "add", "-b", "feature", linked)
		assertWorktreeRemoved(t, repo, linked)
		assertGitOutput(t, repo, "main", "branch", "--format=%(refname:short)")
	}

	mustGit(t, repo, "worktree", "add", "-b", "feature", temporaryPath)
	assertGitOutput(t, temporaryPath, "feature", "branch", "--show-current")

	records, err := os.ReadDir(filepath.Join(repo, ".git", createdBranchDir))
	if err != nil || len(records) != 0 {
		t.Fatalf("new worktree branch records = %v, %v, want none", records, err)
	}
}

func TestClaudeWorktreeMustUseScratchFolderWhenItExists(t *testing.T) {
	repo := newSeededRepo(t)
	root := filepath.Dir(repo)
	temporaryDir := restrictTemporaryDir(t, root)
	scratchDir := filepath.Join(root, "scratch")
	if err := os.Mkdir(scratchDir, 0o700); err != nil {
		t.Fatal(err)
	}

	enableGlobalHooks(t, repo)
	mustGit(t, repo, "config", "--global", scratchTmpDirKey, scratchDir)
	t.Setenv("CLAUDECODE", "1")

	scratchPath := filepath.Join(scratchDir, "linked")
	refusal := fmt.Sprintf(msgWorktreeOutsideTemporaryDir, scratchDir) + "\n" + fmt.Sprintf(
		hintTemporaryWorktree,
		scratchPath,
	)
	temporaryPath := filepath.Join(temporaryDir, "linked")

	assertGitRefusal(t, repo, refusal, "worktree", "add", "-b", "feature", temporaryPath)
	assertWorktreeRemoved(t, repo, temporaryPath)

	mustGit(t, repo, "worktree", "add", "-b", "feature", scratchPath)
	assertGitOutput(t, scratchPath, "feature", "branch", "--show-current")
}

func TestClaudeWorktreeReadsRepositoryScratchFolderWithWorktreeConfig(t *testing.T) {
	repo := newSeededRepo(t)
	root := filepath.Dir(repo)
	temporaryDir := restrictTemporaryDir(t, root)
	scratchDir := filepath.Join(root, "scratch")
	if err := os.Mkdir(scratchDir, 0o700); err != nil {
		t.Fatal(err)
	}

	enableGlobalHooks(t, repo)
	mustGit(t, repo, "config", "--local", "extensions.worktreeConfig", "true")
	mustGit(t, repo, "config", "--local", scratchTmpDirKey, scratchDir)
	t.Setenv("CLAUDECODE", "1")

	scratchPath := filepath.Join(scratchDir, "linked")
	refusal := fmt.Sprintf(msgWorktreeOutsideTemporaryDir, scratchDir) + "\n" + fmt.Sprintf(
		hintTemporaryWorktree,
		scratchPath,
	)
	temporaryPath := filepath.Join(temporaryDir, "linked")

	assertGitRefusal(t, repo, refusal, "worktree", "add", "-b", "feature", temporaryPath)
	assertWorktreeRemoved(t, repo, temporaryPath)

	mustGit(t, repo, "worktree", "add", "-b", "feature", scratchPath)
	assertGitOutput(t, scratchPath, "feature", "branch", "--show-current")
}

func TestRefusedWorktreeDeletesOnlyTheBranchItCreated(t *testing.T) {
	root := newGitFixture(t)
	origin := newOriginRepo(t, root, "upstream")
	mustGit(t, origin.work, "push", "origin", "main:shared")
	repo := filepath.Join(root, "clone")
	mustGit(t, root, "clone", origin.bare, repo)
	linked := filepath.Join(repo, ".claude", "linked")
	enableGlobalHooks(t, repo)
	mustGit(t, repo, "branch", "feature")

	for _, scenario := range []struct {
		name string
		args []string
	}{
		{"folder name", []string{linked}},
		{"upstream branch", []string{"-b", "shared", linked, "origin/shared"}},
		{"existing branch", []string{linked, "feature"}},
		{"reset branch", []string{"-B", "feature", linked}},
	} {
		t.Run(
			scenario.name,
			func(t *testing.T) {
				args := append([]string{"worktree", "add"}, scenario.args...)
				assertGitRefusal(t, repo, msgNestedWorktree, args...)
				assertWorktreeRemoved(t, repo, linked)
				assertGitOutput(
					t,
					repo,
					"feature\nmain",
					"branch",
					"--sort=refname",
					"--format=%(refname:short)",
				)

				config := gitOutputForTest(t, repo, "config", "--local", "--list")
				if strings.Contains(config, "branch.shared.") {
					t.Fatalf("Git configuration still has the deleted branch:\n%s", config)
				}
			},
		)
	}
}

func TestClaudeWorktreeInClaudeFolderOutsideRepositoryIsAllowed(t *testing.T) {
	repo := newSeededRepo(t)
	linked := filepath.Join(filepath.Dir(repo), ".claude", "worktrees", "feature")
	enableGlobalHooks(t, repo)
	t.Setenv("CLAUDECODE", "1")

	mustGit(t, repo, "worktree", "add", "-b", "feature", linked)
	assertGitOutput(t, linked, "feature", "branch", "--show-current")
}

func TestClaudeSubmoduleUpdateChecksOutPinnedCommit(t *testing.T) {
	fixture := newSubmoduleFixture(t)
	enableAgentPolicy(t, fixture.root)
	output, err := runGitResult(
		t,
		fixture.superproject,
		"submodule",
		"update",
		"--init",
		submodulePath,
	)
	if err != nil {
		t.Fatalf("git submodule update --init: %v\n%s", err, output)
	}

	assertHeadAtGitlink(t, fixture.superproject, submodulePath)
}

func TestClaudeSubmoduleUpdateChecksOutPinnedCommitAtNonASCIIPath(t *testing.T) {
	fixture := newSubmoduleFixtureAt(t, nonASCIISubmodulePath)
	enableAgentPolicy(t, fixture.root)
	output, err := runGitResult(
		t,
		fixture.superproject,
		"submodule",
		"update",
		"--init",
		nonASCIISubmodulePath,
	)
	if err != nil {
		t.Fatalf("git submodule update --init: %v\n%s", err, output)
	}

	assertHeadAtGitlink(t, fixture.superproject, nonASCIISubmodulePath)
}

func TestClaudeRecursiveSubmoduleUpdateChecksOutNestedPinnedCommit(t *testing.T) {
	fixture := newSubmoduleFixture(t)
	enableAgentPolicy(t, fixture.root)
	output, err := runGitResult(
		t,
		fixture.superproject,
		"submodule",
		"update",
		"--init",
		"--recursive",
	)
	if err != nil {
		t.Fatalf("git submodule update --init --recursive: %v\n%s", err, output)
	}

	assertHeadAtGitlink(t, fixture.superproject, submodulePath)
	assertHeadAtGitlink(t, filepath.Join(fixture.superproject, submodulePath), nestedSubmodulePath)
}

func TestClaudeDetachSubmoduleAwayFromGitlinkIsRefused(t *testing.T) {
	fixture := newSubmoduleFixture(t)
	enableAgentPolicy(t, fixture.root)
	if output, err := runGitResult(
		t,
		fixture.superproject,
		"submodule",
		"update",
		"--init",
		submodulePath,
	); err != nil {
		t.Fatalf("git submodule update --init: %v\n%s", err, output)
	}

	submodule := filepath.Join(fixture.superproject, submodulePath)
	if output, err := runGitResult(t, submodule, "checkout", "main"); err != nil {
		t.Fatalf("git checkout main in submodule: %v\n%s", err, output)
	}

	output, err := runGitResult(t, submodule, "checkout", "--detach", fixture.submoduleBase)
	if err == nil {
		t.Fatalf(
			"git checkout --detach %s in submodule succeeded, want refusal\n%s",
			fixture.submoduleBase,
			output,
		)
	}

	if !strings.Contains(output, msgLeaveDefault) {
		t.Fatalf("detach refusal output missing %q:\n%s", msgLeaveDefault, output)
	}

	branch := gitOutputForTest(t, submodule, "symbolic-ref", "--short", "HEAD")
	if branch != "main" {
		t.Fatalf("submodule HEAD = %q after refused detach, want main", branch)
	}
}

func TestClaudeCommitOnUnprotectedDefaultBranchIsAllowed(t *testing.T) {
	fixture := newSubmoduleFixture(t)
	enableAgentPolicy(t, fixture.root)
	if output, err := runGitResult(
		t,
		fixture.superproject,
		"submodule",
		"update",
		"--init",
		submodulePath,
	); err != nil {
		t.Fatalf("git submodule update --init: %v\n%s", err, output)
	}

	submodule := filepath.Join(fixture.superproject, submodulePath)
	if output, err := runGitResult(t, submodule, "checkout", "main"); err != nil {
		t.Fatalf("git checkout main in submodule: %v\n%s", err, output)
	}

	for _, repo := range []string{fixture.superproject, submodule} {
		before := gitOutputForTest(t, repo, "rev-parse", "HEAD")
		output, err := runGitResult(t, repo, "commit", "--allow-empty", "-m", "agent commit")
		if err != nil {
			t.Fatalf("git commit on unprotected main in %s failed: %v\n%s", repo, err, output)
		}

		after := gitOutputForTest(t, repo, "rev-parse", "HEAD")
		if after == before {
			t.Fatalf("HEAD in %s did not change after allowed commit", repo)
		}
	}
}

func TestReferenceTransactionIgnoresNonPreparingState(t *testing.T) {
	t.Setenv("CLAUDECODE", "1")
	err := ReferenceTransaction(
		context.Background(),
		"committed",
		strings.NewReader("0000000000000000000000000000000000000000 ref:refs/heads/feature HEAD\n"),
	)
	if err != nil {
		t.Fatalf("ReferenceTransaction(committed) returned error: %v", err)
	}
}

func newGitFixture(t *testing.T) string {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatalf("resolve Git fixture: %v", err)
	}

	home := filepath.Join(root, "home")
	if err := os.Mkdir(home, 0o700); err != nil {
		t.Fatal(err)
	}

	if config := os.Getenv("GH_CONFIG_DIR"); config == "" {
		if configHome := os.Getenv("XDG_CONFIG_HOME"); configHome != "" {
			t.Setenv("GH_CONFIG_DIR", filepath.Join(configHome, "gh"))
		} else {
			t.Setenv("GH_CONFIG_DIR", filepath.Join(os.Getenv("HOME"), ".config", "gh"))
		}
	}

	t.Setenv("HOME", home)
	t.Setenv("TMPDIR", filepath.Dir(root))
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(root, "gitconfig"))
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_CONFIG_COUNT", "0")
	t.Setenv("GIT_EMAIL_RULES", filepath.Join(root, "missing-email-rules"))
	t.Setenv("DOTFILES_LOG", filepath.Join(root, "dots.log"))
	t.Setenv("DOTDOTFILES", filepath.Join(home, ".dotfiles"))

	for _, setting := range [][2]string{
		{"user.name", "Test User"},
		{"user.email", "test@example.invalid"},
		{"commit.gpgsign", "false"},
		{"init.defaultBranch", "main"},
		{"protocol.file.allow", "always"},
		{"core.hooksPath", filepath.Join(root, "no-hooks")},
	} {
		mustGit(t, root, "config", "--global", setting[0], setting[1])
	}

	return root
}

func newSeededRepo(t *testing.T) string {
	t.Helper()
	root := newGitFixture(t)
	repo := filepath.Join(root, "repo")
	mustGit(t, root, "init", "--quiet", repo)
	mustGit(t, repo, "commit", "--allow-empty", "-m", "seed")

	return repo
}

func enableGlobalHooks(t *testing.T, repo string) {
	t.Helper()
	root := filepath.Dir(os.Getenv("GIT_CONFIG_GLOBAL"))
	binary := dotsBinaryForTest(t)
	hooks := referenceHooksForTest(t)
	mustGit(t, repo, "config", "--global", "core.hooksPath", hooks)
	registerNativeHook(
		t,
		repo,
		"reference-transaction",
		filepath.Join(hooks, "reference-transaction-policy.sh"),
	)
	mustGit(t, repo, "config", "--global", "goodkind.protectedBranchEnforcePath", root)
	mustGit(t, repo, "config", "--global", scratchTmpDirKey, filepath.Join(root, "missing-scratch"))
	t.Setenv("DOTS_BINARY", binary)
	t.Setenv("DOTS_BINARY_DIR", filepath.Dir(binary))
	t.Setenv("DOTS_BUILD_HASH_FILE", filepath.Join(filepath.Dir(binary), ".dots.build.hash"))
	t.Setenv("DOTS_BUILD_LOCK_FILE", filepath.Join(filepath.Dir(binary), ".dots.build.lock"))
	t.Setenv("GO_LOCAL_ROOT", filepath.Join(root, "go"))

	for key, value := range dotsGoEnv {
		t.Setenv(key, value)
	}
}

func enableNativePreCommit(t *testing.T, repo string, dependencies ...string) {
	t.Helper()
	binary := dotsBinaryForTest(t)
	bin := t.TempDir()

	for _, executable := range append([]string{"git"}, dependencies...) {
		path, err := exec.LookPath(executable)
		if err != nil {
			t.Fatal(err)
		}

		if err := os.Symlink(path, filepath.Join(bin, executable)); err != nil {
			t.Fatal(err)
		}
	}

	quote := func(value string) string {
		return "'" + strings.ReplaceAll(value, "'", "'\"'\"'") + "'"
	}
	command := "PATH=" + quote(bin) + " " + quote(binary) + " git-hook pre-commit"
	registerNativeHook(t, repo, "pre-commit", command)
}

func registerNativeHook(t *testing.T, repo string, event string, command string) {
	t.Helper()
	name := "dotfiles-" + event
	mustGit(t, repo, "config", "--global", "hook."+name+".event", event)
	mustGit(t, repo, "config", "--global", "hook."+name+".command", command)
	output, err := runGitResult(t, repo, "hook", "list", "-z", event)
	if err != nil && strings.Contains(output, "usage: git hook") {
		t.Skip("Git 2.54 or newer is required for configured hooks")
	}

	if err != nil || !slices.Contains(strings.Split(output, "\x00"), name) {
		t.Fatalf("Git did not select the configured %s hook: %v\n%s", event, err, output)
	}
}

func sourceRootForTest() string {
	_, file, _, _ := runtime.Caller(0)
	return filepath.Clean(filepath.Join(filepath.Dir(file), "..", "..", ".."))
}

func globalHooksDir(t *testing.T) string {
	t.Helper()
	return filepath.Join(sourceRootForTest(), "git-global-hooks")
}

const (
	submodulePath       = "third_party/gksyntax"
	nestedSubmodulePath = "grammars/swift"
	// nonASCIISubmodulePath is C-quoted by ls-files unless -z is passed.
	nonASCIISubmodulePath = "third_party/modé"
)

type submoduleFixture struct {
	root          string
	superproject  string
	submoduleBase string
}

// newSubmoduleFixture creates two levels of submodules.
// Each origin has a base commit, a pinned commit, and a newer tip on main.
func newSubmoduleFixture(t *testing.T) submoduleFixture {
	t.Helper()
	return newSubmoduleFixtureAt(t, submodulePath)
}

// newSubmoduleFixtureAt uses path for the top-level submodule.
func newSubmoduleFixtureAt(t *testing.T, path string) submoduleFixture {
	t.Helper()
	root := newGitFixture(t)

	nestedOrigin := newOriginRepo(t, root, "grammar")
	nestedPin := commitToOrigin(t, nestedOrigin.work, "pin")
	commitToOrigin(t, nestedOrigin.work, "tip")

	submoduleOrigin := newOriginRepo(t, root, "gksyntax")
	mustGit(t, submoduleOrigin.work, "submodule", "add", nestedOrigin.bare, nestedSubmodulePath)
	mustGit(
		t,
		filepath.Join(submoduleOrigin.work, nestedSubmodulePath),
		"checkout",
		"--quiet",
		nestedPin,
	)
	mustGit(t, submoduleOrigin.work, "add", nestedSubmodulePath)
	submodulePin := commitToOrigin(t, submoduleOrigin.work, "pin")
	commitToOrigin(t, submoduleOrigin.work, "tip")

	superOrigin := newOriginRepo(t, root, "super")
	mustGit(t, superOrigin.work, "submodule", "add", submoduleOrigin.bare, path)
	mustGit(t, filepath.Join(superOrigin.work, path), "checkout", "--quiet", submodulePin)
	mustGit(t, superOrigin.work, "add", path)
	commitToOrigin(t, superOrigin.work, "pin")

	superproject := filepath.Join(root, "clone")
	mustGit(t, root, "clone", "--quiet", superOrigin.bare, superproject)

	return submoduleFixture{
		root:          root,
		superproject:  superproject,
		submoduleBase: submoduleOrigin.base,
	}
}

type originRepo struct {
	bare string
	work string
	base string
}

// newOriginRepo pushes a base commit and sets main to track origin/main.
func newOriginRepo(t *testing.T, root string, name string) originRepo {
	t.Helper()
	bare := filepath.Join(root, name+".git")
	work := filepath.Join(root, name+"-work")
	mustGit(t, root, "init", "--quiet", "--bare", bare)
	mustGit(t, root, "init", "--quiet", work)
	mustGit(t, work, "remote", "add", "origin", bare)
	mustGit(t, work, "commit", "--quiet", "--allow-empty", "-m", "base")
	mustGit(t, work, "push", "--quiet", "--set-upstream", "origin", "main")

	return originRepo{bare: bare, work: work, base: gitOutputForTest(t, work, "rev-parse", "HEAD")}
}

func commitToOrigin(t *testing.T, work string, message string) string {
	t.Helper()
	mustGit(t, work, "commit", "--quiet", "--allow-empty", "-m", message)
	mustGit(t, work, "push", "--quiet", "origin", "main")

	return gitOutputForTest(t, work, "rev-parse", "HEAD")
}

func enableAgentPolicy(t *testing.T, root string) {
	t.Helper()
	enableGlobalHooks(t, root)
	enableNativePreCommit(t, root)
	t.Setenv("CLAUDECODE", "1")
}

func referenceHooksForTest(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	directory := filepath.Join(root, "git-global-hooks")
	if err := os.Mkdir(directory, 0o700); err != nil {
		t.Fatal(err)
	}

	for _, name := range []string{
		"reference-transaction",
		"reference-transaction-policy.sh",
		"pre-rebase",
		"chain-hook.sh",
		"protected-branch-policy.sh",
		"invoke-dots-git-hook.sh",
		"new-worktree-branch.sh",
	} {
		if err := os.Symlink(
			filepath.Join(globalHooksDir(t), name),
			filepath.Join(directory, name),
		); err != nil {
			t.Fatal(err)
		}
	}

	for _, name := range []string{"config", "dots"} {
		if err := os.Symlink(
			filepath.Join(sourceRootForTest(), name),
			filepath.Join(root, name),
		); err != nil {
			t.Fatal(err)
		}
	}

	return directory
}

func assertHeadAtGitlink(t *testing.T, superproject string, path string) {
	t.Helper()
	entry := gitOutputForTest(t, superproject, "ls-files", "--stage", "--", path)
	fields := strings.Fields(entry)
	if len(fields) != 4 || fields[0] != gitlinkMode {
		t.Fatalf(
			"ls-files --stage %s in %s = %q, want one gitlink entry",
			path,
			superproject,
			entry,
		)
	}

	head := gitOutputForTest(t, filepath.Join(superproject, path), "rev-parse", "HEAD")
	if head != fields[1] {
		t.Fatalf("%s HEAD = %s, want gitlink %s", path, head, fields[1])
	}
}

func assertGitOutput(t *testing.T, dir, want string, args ...string) {
	t.Helper()
	if got := gitOutputForTest(t, dir, args...); got != want {
		t.Fatalf("git %v = %q, want %q", args, got, want)
	}
}

func assertGitRefusal(t *testing.T, dir, message string, args ...string) {
	t.Helper()
	output, err := runGitResult(t, dir, args...)
	if err == nil || !strings.Contains(output, message) {
		t.Fatalf("git %v error = %v, want refusal %q:\n%s", args, err, message, output)
	}
}

func mustGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	if output, err := runGitResult(t, dir, args...); err != nil {
		t.Fatalf("git %v in %s: %v\n%s", args, dir, err, output)
	}
}

func gitOutputForTest(t *testing.T, dir string, args ...string) string {
	t.Helper()
	command := exec.Command("git", args...)
	command.Dir = dir
	output, err := command.Output()
	if err != nil {
		t.Fatalf("git %v in %s: %v", args, dir, err)
	}

	return strings.TrimSpace(string(output))
}

func runGitResult(t *testing.T, dir string, args ...string) (string, error) {
	t.Helper()
	command := exec.Command("git", args...)
	command.Dir = dir
	output, err := command.CombinedOutput()

	return string(output), err
}

func TestClaudePrimaryBranchGuardWithoutUpstream(t *testing.T) {
	for _, operation := range [][]string{{"switch", "-c", "feature"}, {"checkout", "--detach"}} {
		t.Run(
			strings.Join(operation, " "),
			func(t *testing.T) {
				repo := newSeededRepo(t)
				mustGit(t, repo, "config", "goodkind.protectedBranchEnforcePath", repo)
				t.Setenv("CLAUDECODE", "1")
				enableGlobalHooks(t, repo)
				output, err := runGitResult(t, repo, operation...)
				if err == nil || !strings.Contains(output, msgLeaveDefault) {
					t.Fatalf(
						"git %v error = %v, want default branch refusal:\n%s",
						operation,
						err,
						output,
					)
				}

				if branch := gitOutputForTest(
					t,
					repo,
					"symbolic-ref",
					"--short",
					"HEAD",
				); branch != "main" {
					t.Fatalf("branch after refused operation = %q, want main", branch)
				}
			},
		)
	}
}

func TestClaudeUnprotectedPrimaryMutations(t *testing.T) {
	for _, origin := range []string{
		"",
		"https://gitlab.com/example/project.git",
		"https://github.com/invalid",
	} {
		t.Run(
			origin,
			func(t *testing.T) {
				repo := newSeededRepo(t)
				mustGit(t, repo, "config", "goodkind.protectedBranchEnforcePath", repo)
				if origin != "" {
					mustGit(t, repo, "remote", "add", "origin", origin)
				}

				t.Setenv("CLAUDECODE", "1")
				enableGlobalHooks(t, repo)
				enableNativePreCommit(t, repo)
				output, err := runGitResult(t, repo, "commit", "--allow-empty", "-m", "allowed")
				if err != nil {
					t.Fatalf("unprotected commit failed: %v\n%s", err, output)
				}

				if origin == "https://github.com/invalid" &&
					!strings.Contains(output, "lookup failed") {
					t.Fatalf("failed lookup did not report its error:\n%s", output)
				}

				if err := os.WriteFile(
					filepath.Join(repo, "change.txt"),
					[]byte("stash\n"),
					0o600,
				); err != nil {
					t.Fatal(err)
				}

				mustGit(t, repo, "add", "change.txt")
				mustGit(t, repo, "stash", "push", "-m", "allowed")
				mustGit(t, repo, "stash", "pop")
			},
		)
	}
}

func TestNativePreCommitIdentityPrecedence(t *testing.T) {
	repo := newSeededRepo(t)
	enableNativePreCommit(t, repo)
	rules := filepath.Join(filepath.Dir(repo), "email-rules")
	t.Setenv("GIT_EMAIL_RULES", rules)
	writeTestFile(
		t,
		rules,
		"* fallback@example.invalid Fallback User\n"+
			repo+" base@example.invalid Base User\n",
	)
	writeTestFile(t, rules+".local", repo+" test@example.invalid Test User\n")
	commit := []string{"commit", "--allow-empty", "-m", "identity test"}
	mustGit(t, repo, commit...)

	before := gitOutputForTest(t, repo, "rev-parse", "HEAD")
	mustGit(t, repo, "config", "goodkind.allowedEmail", "configured@example.invalid")
	mustGit(t, repo, commit...)
	assertGitOutput(t, repo, before, "rev-parse", "HEAD^")

	before = gitOutputForTest(t, repo, "rev-parse", "HEAD")
	mustGit(t, repo, "config", "goodkind.allowedName", "Configured User")
	assertGitRefusal(
		t,
		repo,
		"Allowed Git identity: \"Configured User\" <configured@example.invalid>",
		commit...,
	)
	assertGitOutput(t, repo, before, "rev-parse", "HEAD")

	mustGit(t, repo, "config", "user.email", "configured@example.invalid")
	mustGit(t, repo, "config", "user.name", "Configured User")
	mustGit(t, repo, commit...)
	assertGitOutput(
		t,
		repo,
		"Configured User <configured@example.invalid>",
		"log",
		"-1",
		"--format=%an <%ae>",
	)
}

func TestNativePreCommitChainsHooksOnce(t *testing.T) {
	repo := newSeededRepo(t)
	enableNativePreCommit(t, repo)
	linked := filepath.Join(filepath.Dir(repo), "linked")
	mustGit(t, repo, "worktree", "add", "-b", "feature", linked)
	commonDir := gitOutputForTest(
		t,
		linked,
		"rev-parse",
		"--path-format=absolute",
		"--git-common-dir",
	)
	gitDir := gitOutputForTest(t, linked, "rev-parse", "--absolute-git-dir")
	homeHook := filepath.Join(os.Getenv("HOME"), ".git-hooks", "pre-commit")
	commonHook := filepath.Join(commonDir, "hooks", "pre-commit")
	worktreeHook := filepath.Join(gitDir, "hooks", "pre-commit")
	fixtureHook := filepath.Join(t.TempDir(), "print-worktree")
	if err := os.WriteFile(fixtureHook, []byte("#!/bin/sh\npwd\n"), 0o700); err != nil {
		t.Fatal(err)
	}

	for _, hook := range []string{homeHook, commonHook, worktreeHook} {
		if err := os.MkdirAll(filepath.Dir(hook), 0o700); err != nil {
			t.Fatal(err)
		}

		if err := os.Symlink(fixtureHook, hook); err != nil {
			t.Fatal(err)
		}
	}

	commit := []string{"commit", "--allow-empty", "-m", "chaining test"}
	assertOnce := func() {
		t.Helper()
		output, err := runGitResult(t, linked, commit...)
		if err != nil || strings.Count(output, linked+"\n") != 1 {
			t.Fatalf("git commit error = %v, want one hook invocation:\n%s", err, output)
		}
	}
	assertOnce()
	mustGit(t, linked, "config", "core.hooksPath", filepath.Dir(commonHook))
	assertOnce()
}

func TestNativePreCommitGitleaksScansStagedContent(t *testing.T) {
	if _, err := exec.LookPath("gitleaks"); errors.Is(err, exec.ErrNotFound) {
		t.Skip("Gitleaks is not installed")
	} else if err != nil {
		t.Fatal(err)
	}

	repo := newSeededRepo(t)
	enableNativePreCommit(t, repo, "gitleaks")
	writeTestFile(
		t,
		filepath.Join(repo, ".gitleaks.toml"),
		`[[rules]]
id = 'dotfiles-synthetic-test'
description = 'The test rule matches a synthetic marker.'
regex = 'fixture-mark-[0-9]{6}'
`,
	)
	const syntheticMarker = "fixture-mark-804291"
	fixture := filepath.Join(repo, "fixture.txt")
	writeTestFile(t, fixture, syntheticMarker+"\n")
	mustGit(t, repo, "add", "fixture.txt")
	writeTestFile(t, fixture, "clean content\n")
	before := gitOutputForTest(t, repo, "rev-parse", "HEAD")
	commit := []string{"commit", "-m", "scanner test"}
	output, err := runGitResult(t, repo, commit...)
	if strings.Contains(output, syntheticMarker) {
		t.Fatal("Gitleaks printed the synthetic match without redaction")
	}

	if err == nil || !strings.Contains(output, "leaks found: 1") {
		t.Fatalf("git commit error = %v, want one Gitleaks finding:\n%s", err, output)
	}

	assertGitOutput(t, repo, before, "rev-parse", "HEAD")

	mustGit(t, repo, "add", "fixture.txt")
	writeTestFile(t, fixture, syntheticMarker+"\n")
	mustGit(t, repo, commit...)
	assertGitOutput(t, repo, "clean content", "show", "HEAD:fixture.txt")
}

func writeTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestProtectionHelperTargets(t *testing.T) {
	repo := newSeededRepo(t)
	file := filepath.Join(repo, "file.txt")
	if err := os.WriteFile(file, []byte("test\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	missing := filepath.Join(repo, "new", "file.txt")
	for _, args := range [][]string{
		{repo},
		{file},
		{missing},
		{"--dir-only", repo},
		{"--dir-only", file},
		{"--dir-only", missing},
	} {
		command := exec.Command(
			filepath.Join(globalHooksDir(t), "github-pr-protection.sh"),
			args...,
		)
		output, err := command.CombinedOutput()
		if err != nil || strings.TrimSpace(string(output)) != `{"pr_protected":false}` {
			t.Fatalf("helper %v = %s, %v; want false", args, output, err)
		}
	}
}

func TestProtectionHelperLiveGitHub(t *testing.T) {
	protectedRepo := os.Getenv("DOTFILES_TEST_PROTECTED_REPO")
	unprotectedRepo := os.Getenv("DOTFILES_TEST_UNPROTECTED_REPO")
	if protectedRepo == "" || unprotectedRepo == "" {
		t.Skip(
			"set DOTFILES_TEST_PROTECTED_REPO and DOTFILES_TEST_UNPROTECTED_REPO to GitHub owner/repository values",
		)
	}

	for _, scenario := range []struct {
		repository string
		protected  bool
	}{
		{protectedRepo, true},
		{unprotectedRepo, false},
	} {
		t.Run(
			scenario.repository,
			func(t *testing.T) {
				repo := newSeededRepo(t)
				mustGit(t, repo, "commit", "--allow-empty", "-m", "second")
				mustGit(
					t,
					repo,
					"remote",
					"add",
					"origin",
					"https://github.com/"+scenario.repository+".git",
				)
				mustGit(t, repo, "config", "goodkind.protectedBranchEnforcePath", repo)
				t.Setenv("GH_REPO", "github.com/cli/cli")
				command := exec.Command(
					filepath.Join(globalHooksDir(t), "github-pr-protection.sh"),
					filepath.Join(repo, "new", "file.txt"),
				)
				output, err := command.Output()
				if err != nil {
					t.Fatalf("live helper: %v", err)
				}

				var result struct {
					Protected bool `json:"pr_protected"`
				}
				if err := json.Unmarshal(output, &result); err != nil {
					t.Fatalf("decode helper: %v", err)
				}

				if result.Protected != scenario.protected {
					t.Fatalf(
						"helper protection = %t, want %t",
						result.Protected,
						scenario.protected,
					)
				}

				enableGlobalHooks(t, repo)
				enableNativePreCommit(t, repo, "gh")

				for _, provider := range []struct {
					name       string
					marker     string
					restricted bool
				}{
					{name: "human"},
					{name: "Cursor", marker: "CURSOR_AGENT"},
					{name: "Claude", marker: "CLAUDECODE", restricted: true},
					{name: "Codex", marker: "CODEX_CI", restricted: true},
					{name: "Gemini", marker: "GEMINI_CLI", restricted: true},
				} {
					t.Run(
						provider.name,
						func(t *testing.T) {
							if provider.marker != "" {
								t.Setenv(provider.marker, "1")
							}

							before := gitOutputForTest(t, repo, "rev-parse", "HEAD")
							commit := []string{
								"commit",
								"--allow-empty",
								"-m",
								"protection test for " + provider.name,
							}
							if scenario.protected && provider.restricted {
								assertGitRefusal(
									t,
									repo,
									"commit blocked on protected branch",
									commit...,
								)
								assertGitOutput(t, repo, before, "rev-parse", "HEAD")

								return
							}

							output, err := runGitResult(t, repo, commit...)
							if err != nil || strings.Contains(output, "lookup failed") {
								t.Fatalf("git commit error = %v, output:\n%s", err, output)
							}

							assertGitOutput(t, repo, before, "rev-parse", "HEAD^")
						},
					)
				}

				t.Setenv("CLAUDECODE", "1")

				rebase := []string{"rebase", "--force-rebase", "HEAD~1"}
				if scenario.protected {
					assertGitRefusal(t, repo, msgPrimaryWrite, rebase...)
				} else {
					assertGitRefusal(t, repo, msgLeaveDefault, rebase...)
					mustGit(t, repo, "rebase", "--abort")
				}

				assertGitOutput(t, repo, "main", "branch", "--show-current")

				writeTestFile(t, filepath.Join(repo, "change.txt"), "stash\n")
				mustGit(t, repo, "add", "change.txt")
				stash := []string{"stash", "push", "-m", "protection test"}
				if scenario.protected {
					assertGitRefusal(t, repo, msgPrimaryStash, stash...)
				} else {
					mustGit(t, repo, stash...)
				}
			},
		)
	}
}
