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

	"golang.org/x/term"

	"goodkind.io/.dotfiles/internal/agentenv"
)

const (
	claudeFolder     = ".claude"
	createdBranchDir = "dots-new-worktree-branches"
	hookCallerPIDKey = "DOTS_GIT_HOOK_CALLER_PID"
)

var fixedTemporaryRoots = []string{"/tmp", "/private/tmp"}

func settleNewWorktree(ctx context.Context, update refUpdate, refusal *RefusalError) error {
	branch, err := takeCreatedBranch(ctx, update)
	if err != nil {
		return err
	}

	if refusal == nil {
		return nil
	}

	if branch == "" {
		return refusal
	}

	if _, err := gitOutput(ctx, "branch", "-D", "--", branch); err != nil {
		detail := err.Error()
		if exitErr, ok := errors.AsType[*exec.ExitError](err); ok {
			detail = strings.TrimSpace(string(exitErr.Stderr))
		}

		refusal.lines = append(refusal.lines, fmt.Sprintf(hintBranchNotDeleted, branch, detail))
	}

	return refusal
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

func directWorkWorktreeRefusal(worktreePath string) *RefusalError {
	if !insideRepository(filepath.Dir(canonicalGitPath(worktreePath))) {
		return nil
	}

	return refuse(msgDirectWorkWorktree, hintDirectWorkWorktree)
}

func newWorktreeRefusal(worktreePath string) *RefusalError {
	temporaryPath := filepath.Join(os.TempDir(), filepath.Base(worktreePath))
	temporaryHint := fmt.Sprintf(hintTemporaryWorktree, temporaryPath)

	if claudeFolderInRepository(worktreePath) {
		return refuse(msgClaudeWorktree, temporaryHint)
	}

	if !agentenv.Active() || interactiveTerminal() || insideTemporaryDir(worktreePath) {
		return nil
	}

	return refuse(msgWorktreeOutsideTemporaryDir, temporaryHint)
}

func claudeFolderInRepository(path string) bool {
	segments := strings.Split(filepath.Clean(path), string(filepath.Separator))
	for index, segment := range segments {
		if segment != claudeFolder {
			continue
		}

		parent := strings.Join(segments[:index], string(filepath.Separator))
		if parent == "" {
			parent = string(filepath.Separator)
		}

		if insideRepository(parent) {
			return true
		}
	}

	return false
}

func insideRepository(dir string) bool {
	for {
		if _, err := os.Lstat(filepath.Join(dir, ".git")); err == nil {
			return true
		}

		parent := filepath.Dir(dir)
		if parent == dir {
			return false
		}

		dir = parent
	}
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
