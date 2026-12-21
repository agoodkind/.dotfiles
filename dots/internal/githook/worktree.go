package githook

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	"github.com/go-git/go-billy/v5/osfs"
	gitcfg "github.com/go-git/go-git/v5/config"
	"github.com/go-git/go-git/v5/plumbing/cache"
	"github.com/go-git/go-git/v5/storage/filesystem"
	"golang.org/x/term"

	"goodkind.io/.dotfiles/internal/agentenv"
	"goodkind.io/.dotfiles/internal/storage"
)

const (
	createdBranchDir   = "dots-new-worktree-branches"
	hookCallerPIDKey   = "DOTS_GIT_HOOK_CALLER_PID"
	scratchTmpDirKey   = "goodkind.scratchTmpDir"
	scratchSectionName = "goodkind"
	scratchOptionName  = "scratchTmpDir"
)

var (
	defaultScratchRoots = []string{
		"/Volumes/External Storage/tmp",
		"/Volumes/Storage/tmp",
	}
	fixedTemporaryRoots = []string{"/tmp", "/private/tmp"}
)

var errScratchNotDirectory = errors.New("the scratch folder is not a directory")

func applyNewWorktree(
	ctx context.Context,
	worktree newWorktree,
	update refUpdate,
	protected bool,
) error {
	branch, err := takeCreatedBranch(ctx, update)
	if err != nil {
		return err
	}

	refusal, err := newWorktreeRefusal(ctx, worktree.path, protected)
	if err != nil {
		return err
	}

	if refusal == nil {
		return nil
	}

	if branch != "" {
		if _, err := gitOutput(ctx, "branch", "-D", "--", branch); err != nil {
			detail := err.Error()
			if exitErr, ok := errors.AsType[*exec.ExitError](err); ok {
				detail = strings.TrimSpace(string(exitErr.Stderr))
			}

			refusal.lines = append(refusal.lines, fmt.Sprintf(hintBranchNotDeleted, branch, detail))
		}
	}

	if err := removeCreatedFolders(ctx, worktree); err != nil {
		refusal.lines = append(refusal.lines, fmt.Sprintf(hintFoldersNotDeleted, err))
	}

	return refusal
}

func removeCreatedFolders(ctx context.Context, worktree newWorktree) error {
	recordCreated, err := creationTime(ctx, worktree.recordDir)
	if err != nil {
		return err
	}

	path := canonicalGitPath(worktree.path)
	parentCreated, err := creationTime(ctx, filepath.Dir(path))
	if err != nil || !parentCreated.After(recordCreated) {
		return err
	}

	if err := os.Remove(filepath.Join(path, ".git")); err != nil {
		slog.WarnContext(ctx, "removing the link of a refused worktree", "err", err)

		return fmt.Errorf("remove the new worktree link: %w", err)
	}

	for dir := path; ; dir = filepath.Dir(dir) {
		created, err := creationTime(ctx, dir)
		if err != nil || !created.After(recordCreated) {
			return err
		}

		err = os.Remove(dir)
		if errors.Is(err, syscall.ENOTEMPTY) {
			return nil
		}

		if err != nil {
			slog.WarnContext(ctx, "removing a folder of a refused worktree", "err", err)

			return fmt.Errorf("remove a new folder: %w", err)
		}
	}
}

func takeCreatedBranch(ctx context.Context, update refUpdate) (string, error) {
	callerPID, err := strconv.Atoi(os.Getenv(hookCallerPIDKey))
	if err != nil {
		slog.WarnContext(ctx, "reading the Git hook caller process ID", "err", err)

		return "", fmt.Errorf("read %s: %w", hookCallerPIDKey, err)
	}

	commonDir, err := gitCommonDir(ctx)
	if err != nil {
		return "", err
	}

	recordPath := filepath.Join(commonDir, createdBranchDir, strconv.Itoa(callerPID))
	record, err := os.ReadFile(recordPath)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}

	if err != nil {
		slog.WarnContext(ctx, "reading the new worktree branch record", "err", err)

		return "", fmt.Errorf("read new worktree branch record %s: %w", recordPath, err)
	}

	if err := os.Remove(recordPath); err != nil {
		slog.WarnContext(ctx, "removing the new worktree branch record", "err", err)

		return "", fmt.Errorf("remove new worktree branch record %s: %w", recordPath, err)
	}

	commit, refName, _ := strings.Cut(strings.TrimSpace(string(record)), " ")
	branch, symbolic := branchFromSymbolicValue(update.newValue)
	if !symbolic || refName != headsPrefix+branch {
		return "", nil
	}

	current, err := gitOutput(ctx, "rev-parse", "--verify", refName)
	if err != nil {
		return "", err
	}

	if current != commit {
		return "", nil
	}

	return branch, nil
}

func newWorktreeRefusal(
	ctx context.Context,
	worktreePath string,
	protected bool,
) (*RefusalError, error) {
	roots, err := temporaryRoots(ctx)
	if err != nil {
		return nil, err
	}

	temporaryPath := filepath.Join(roots[0], filepath.Base(worktreePath))
	temporaryHint := fmt.Sprintf(hintTemporaryWorktree, temporaryPath)

	nested, err := insideOwnCheckout(ctx, worktreePath)
	if err != nil {
		return nil, err
	}

	if nested {
		return refuse(msgNestedWorktree, temporaryHint), nil
	}

	if !protected || !agentenv.Active() || interactiveTerminal() ||
		insideTemporaryDir(worktreePath, roots) {
		return nil, nil
	}

	return refuse(fmt.Sprintf(msgWorktreeOutsideTemporaryDir, roots[0]), temporaryHint), nil
}

// temporaryRoots returns the folders that may hold an agent worktree.
// Existing scratch folders replace the OS temp folders on a host that has them.
func temporaryRoots(ctx context.Context) ([]string, error) {
	candidates, err := configuredScratchRoots(ctx)
	if err != nil {
		return nil, err
	}

	existing := make([]string, 0, len(candidates))
	for _, candidate := range candidates {
		info, statErr := os.Stat(candidate)
		if errors.Is(statErr, os.ErrNotExist) {
			continue
		}

		if statErr != nil {
			slog.WarnContext(
				ctx,
				"inspecting the scratch folder",
				"path",
				candidate,
				"err",
				statErr,
			)

			return nil, fmt.Errorf("inspect scratch folder %s: %w", candidate, statErr)
		}

		if !info.IsDir() {
			return nil, fmt.Errorf("%w: %s", errScratchNotDirectory, candidate)
		}

		existing = append(existing, candidate)
	}

	if len(existing) > 0 {
		return existing, nil
	}

	return append([]string{os.TempDir()}, fixedTemporaryRoots...), nil
}

func configuredScratchRoots(ctx context.Context) ([]string, error) {
	configured, err := readScratchTmpDirConfig(ctx)
	if err != nil {
		return nil, err
	}

	if configured != "" {
		return []string{expandHomePath(configured)}, nil
	}

	return storage.TempRoots("", defaultScratchRoots), nil
}

func readScratchTmpDirConfig(ctx context.Context) (string, error) {
	if value, err := readRepoScratchTmpDir(ctx); err != nil || value != "" {
		return value, err
	}

	if value, err := readGlobalScratchTmpDir(ctx); err != nil || value != "" {
		return value, err
	}

	if os.Getenv("GIT_CONFIG_NOSYSTEM") == "1" {
		return "", nil
	}

	systemCfg, err := gitcfg.LoadConfig(gitcfg.SystemScope)
	if err != nil {
		slog.WarnContext(ctx, "reading system git config", "err", err)

		return "", fmt.Errorf("read system git config: %w", err)
	}

	return scratchOptionFromConfig(systemCfg), nil
}

// readRepoScratchTmpDir reads the scratch setting from the shared repository
// config file.
//
// It reads the file through go-git storage instead of opening the
// repository. The go-git v5 repository open rejects extensions such as
// worktreeConfig, which plain Git accepts.
//
// Result for a repository config that contains this section:
//
//	[goodkind]
//		scratchTmpDir = /Volumes/Scratch/tmp
//
//	"/Volumes/Scratch/tmp", nil
func readRepoScratchTmpDir(ctx context.Context) (string, error) {
	commonDir, err := gitCommonDir(ctx)
	if err != nil {
		return "", err
	}

	repoStorage := filesystem.NewStorage(osfs.New(commonDir), cache.NewObjectLRUDefault())
	cfg, err := repoStorage.Config()
	if err != nil {
		slog.WarnContext(ctx, "reading repository git config", "err", err)

		return "", fmt.Errorf("read repository git config: %w", err)
	}

	return scratchOptionFromConfig(cfg), nil
}

func readGlobalScratchTmpDir(ctx context.Context) (string, error) {
	if globalPath := os.Getenv("GIT_CONFIG_GLOBAL"); globalPath != "" {
		return readScratchTmpDirFile(ctx, globalPath)
	}

	globalCfg, err := gitcfg.LoadConfig(gitcfg.GlobalScope)
	if err != nil {
		slog.WarnContext(ctx, "reading global git config", "err", err)

		return "", fmt.Errorf("read global git config: %w", err)
	}

	return scratchOptionFromConfig(globalCfg), nil
}

func readScratchTmpDirFile(ctx context.Context, path string) (string, error) {
	cleanPath := filepath.Clean(path)
	root, err := os.OpenRoot(filepath.Dir(cleanPath))
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}

	if err != nil {
		slog.WarnContext(ctx, "opening GIT_CONFIG_GLOBAL dir", "path", cleanPath, "err", err)

		return "", fmt.Errorf("open GIT_CONFIG_GLOBAL dir %s: %w", cleanPath, err)
	}

	defer func() { _ = root.Close() }()

	file, err := root.Open(filepath.Base(cleanPath))
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}

	if err != nil {
		slog.WarnContext(ctx, "opening GIT_CONFIG_GLOBAL", "path", cleanPath, "err", err)

		return "", fmt.Errorf("open GIT_CONFIG_GLOBAL %s: %w", cleanPath, err)
	}

	defer func() { _ = file.Close() }()

	cfg, err := gitcfg.ReadConfig(file)
	if err != nil {
		slog.WarnContext(ctx, "parsing GIT_CONFIG_GLOBAL", "path", cleanPath, "err", err)

		return "", fmt.Errorf("parse GIT_CONFIG_GLOBAL %s: %w", cleanPath, err)
	}

	return scratchOptionFromConfig(cfg), nil
}

func scratchOptionFromConfig(cfg *gitcfg.Config) string {
	if cfg == nil || cfg.Raw == nil || !cfg.Raw.HasSection(scratchSectionName) {
		return ""
	}

	return strings.TrimSpace(cfg.Raw.Section(scratchSectionName).Option(scratchOptionName))
}

func expandHomePath(path string) string {
	if path == "~" {
		if home, err := os.UserHomeDir(); err == nil {
			return home
		}
	}

	if rest, ok := strings.CutPrefix(path, "~/"); ok {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, rest)
		}
	}

	return path
}

func insideOwnCheckout(ctx context.Context, worktreePath string) (bool, error) {
	commonDir, err := gitCommonDir(ctx)
	if err != nil {
		return false, err
	}

	env, err := envWithoutRepository(ctx)
	if err != nil {
		return false, err
	}

	commonDir = canonicalGitPath(commonDir)
	dir := canonicalGitPath(worktreePath)

	for parent := filepath.Dir(dir); parent != dir; parent = filepath.Dir(dir) {
		dir = parent
		if _, err := os.Lstat(filepath.Join(dir, ".git")); err != nil {
			continue
		}

		if checkoutCommonDir(ctx, env, dir) == commonDir {
			return true, nil
		}
	}

	return false, nil
}

func checkoutCommonDir(ctx context.Context, env []string, dir string) string {
	command := exec.CommandContext(
		ctx,
		"git",
		"-C",
		dir,
		"rev-parse",
		"--path-format=absolute",
		"--is-inside-work-tree",
		"--git-common-dir",
	)
	command.Env = env
	output, err := command.Output()
	if err != nil {
		slog.WarnContext(ctx, "cannot inspect a parent repository", "path", dir, "err", err)

		return ""
	}

	insideWorkTree, commonDir, _ := strings.Cut(strings.TrimSpace(string(output)), "\n")
	if insideWorkTree != "true" {
		return ""
	}

	return canonicalGitPath(commonDir)
}

func interactiveTerminal() bool {
	return term.IsTerminal(int(os.Stderr.Fd()))
}

func insideTemporaryDir(path string, roots []string) bool {
	paths := []string{filepath.Clean(path), canonicalGitPath(path)}

	for _, root := range roots {
		for _, candidateRoot := range []string{filepath.Clean(root), canonicalGitPath(root)} {
			for _, candidatePath := range paths {
				if pathWithin(candidatePath, candidateRoot) {
					return true
				}
			}
		}
	}

	return false
}

func pathWithin(path string, root string) bool {
	relative, err := filepath.Rel(root, path)
	if err != nil {
		return false
	}

	parentPrefix := ".." + string(filepath.Separator)

	return relative != ".." && !strings.HasPrefix(relative, parentPrefix)
}
