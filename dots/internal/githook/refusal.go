package githook

import "strings"

const (
	msgLeaveDefault   = "error: agent harness cannot leave the default branch on the primary checkout."
	hintLeaveDefault  = "  Stay on the default branch here. `git fetch`, `git pull origin main`, and `git reset --hard origin/<branch>` are allowed. Do other git work in a linked worktree."
	msgPrimaryStash   = "error: agent harness cannot update the stash on the primary checkout."
	hintPrimaryStash  = "  `git stash list` and `git stash show` are allowed here. Do other git work in a linked worktree."
	msgPrimaryWrite   = "error: agent harness cannot commit or rebase on the primary checkout."
	hintPrimaryWrite  = "  Do local git work in a linked worktree."
	msgLinkedDefault  = "error: agent harness cannot check out the default branch in a linked worktree."
	hintLinkedDefault = "  Use a feature branch in this worktree."
)

const (
	msgDirectWorkWorktree          = "error: cannot create a worktree inside a repository."
	hintDirectWorkWorktree         = "  Work directly in the repository, or create the worktree outside it."
	msgClaudeWorktree              = "error: cannot create a worktree inside a .claude folder of a repository."
	msgWorktreeOutsideTemporaryDir = "error: agent harness cannot create a worktree outside the OS temp directory."
	hintTemporaryWorktree          = "  Git did not create the worktree. Create it at `%s`."
	hintBranchNotDeleted           = "  Git could not delete the new branch %s: %s"
)

// RefusalError is a policy block. Git should print the message and exit 1.
type RefusalError struct {
	lines []string
}

// Error returns the refusal message and hint joined by newlines.
func (r *RefusalError) Error() string {
	if r == nil {
		return ""
	}

	return strings.Join(r.lines, "\n")
}

func refuse(message string, hint string) *RefusalError {
	return &RefusalError{lines: []string{message, hint}}
}
