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

	"golang.org/x/term"

	"goodkind.io/.dotfiles/internal/agentenv"
)

const (
	createdBranchDir = "dots-new-worktree-branches"
	hookCallerPIDKey = "DOTS_GIT_HOOK_CALLER_PID"
)

var fixedTemporaryRoots = []string{"/tmp", "/private/tmp"}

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
	temporaryPath := filepath.Join(os.TempDir(), filepath.Base(worktreePath))
	temporaryHint := fmt.Sprintf(hintTemporaryWorktree, temporaryPath)

	nested, err := insideOwnCheckout(ctx, worktreePath)
	if err != nil {
		return nil, err
	}

	if nested {
		return refuse(msgNestedWorktree, temporaryHint), nil
	}

	if !protected || !agentenv.Active() || interactiveTerminal() ||
		insideTemporaryDir(worktreePath) {
		return nil, nil
	}

	return refuse(msgWorktreeOutsideTemporaryDir, temporaryHint), nil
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

func insideTemporaryDir(path string) bool {
	roots := append([]string{os.TempDir()}, fixedTemporaryRoots...)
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
