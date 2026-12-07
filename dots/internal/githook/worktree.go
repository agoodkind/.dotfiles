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

func applyNewWorktree(ctx context.Context, worktreePath string) error {
	if claudeFolderInRepository(worktreePath) {
		return refuse(msgClaudeWorktree, hintClaudeWorktree)
	}

	if !agentenv.Active() || interactiveTerminal() || insideTemporaryDir(worktreePath) {
		return nil
	}

	return confirmWorktreeOutsideTemporaryDir(ctx, worktreePath)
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

func confirmWorktreeOutsideTemporaryDir(ctx context.Context, worktreePath string) error {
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

	return &RefusalError{lines: []string{msgWorktreeOutsideTemporaryDir}}
}
