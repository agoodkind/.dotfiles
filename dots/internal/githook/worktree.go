package githook

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/term"

	"goodkind.io/.dotfiles/internal/agentenv"
)

const (
	claudeFolder            = ".claude"
	worktreeConfirmationDir = "dots-worktree-confirmations"
)

var fixedTemporaryRoots = []string{"/tmp", "/private/tmp"}

func applyNewWorktree(ctx context.Context, worktreePath string, update refUpdate) error {
	checkoutTarget := update.newValue
	if branch, symbolic := branchFromSymbolicValue(update.newValue); symbolic {
		checkoutTarget = branch
	}

	temporaryPath := filepath.Join(os.TempDir(), filepath.Base(worktreePath))
	temporaryCommand := worktreeAddCommand(temporaryPath, checkoutTarget)
	temporaryHint := fmt.Sprintf(hintTemporaryWorktree, temporaryCommand)

	if claudeFolderInRepository(worktreePath) {
		return refuse(msgClaudeWorktree, temporaryHint)
	}

	if !agentenv.Active() || interactiveTerminal() || insideTemporaryDir(worktreePath) {
		return nil
	}

	requestedHint := fmt.Sprintf(
		hintRequestedWorktree,
		worktreeAddCommand(worktreePath, checkoutTarget),
	)
	refusal := &RefusalError{
		lines: []string{
			msgWorktreeOutsideTemporaryDir,
			temporaryHint,
			requestedHint,
			hintAskUserForWorktree,
		},
	}

	return confirmWorktreeOutsideTemporaryDir(ctx, worktreePath, refusal)
}

func worktreeAddCommand(path string, checkoutTarget string) string {
	return worktreeAddCommandStart + shellWord(path) + " " + shellWord(checkoutTarget)
}

func shellWord(value string) string {
	safe := value != "" && strings.IndexFunc(value, unsafeShellRune) == -1
	if safe {
		return value
	}

	return "'" + strings.ReplaceAll(value, "'", `'\''`) + "'"
}

func unsafeShellRune(character rune) bool {
	isLetter := character >= 'a' && character <= 'z' || character >= 'A' && character <= 'Z'
	isDigit := character >= '0' && character <= '9'
	if isLetter || isDigit {
		return false
	}

	return !strings.ContainsRune("_-./+:@%", character)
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

func confirmWorktreeOutsideTemporaryDir(
	ctx context.Context,
	worktreePath string,
	refusal *RefusalError,
) error {
	commonDir, err := gitOutput(ctx, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return err
	}

	digest := sha256.Sum256([]byte(worktreePath))
	markerDir := filepath.Join(canonicalGitPath(commonDir), worktreeConfirmationDir)
	markerPath := filepath.Join(markerDir, hex.EncodeToString(digest[:]))

	_, statErr := os.Stat(markerPath)
	if statErr == nil {
		if err := os.Remove(markerPath); err != nil {
			slog.WarnContext(ctx, "removing worktree confirmation marker", "err", err)

			return fmt.Errorf("remove worktree confirmation marker %s: %w", markerPath, err)
		}

		return nil
	}

	if !errors.Is(statErr, os.ErrNotExist) {
		slog.WarnContext(ctx, "reading worktree confirmation marker", "err", statErr)

		return fmt.Errorf("read worktree confirmation marker %s: %w", markerPath, statErr)
	}

	if err := os.MkdirAll(markerDir, 0o700); err != nil {
		slog.WarnContext(ctx, "creating worktree confirmation folder", "err", err)

		return fmt.Errorf("create worktree confirmation folder %s: %w", markerDir, err)
	}

	if err := os.WriteFile(markerPath, []byte(worktreePath+"\n"), 0o600); err != nil {
		slog.WarnContext(ctx, "writing worktree confirmation marker", "err", err)

		return fmt.Errorf("write worktree confirmation marker %s: %w", markerPath, err)
	}

	return refusal
}
