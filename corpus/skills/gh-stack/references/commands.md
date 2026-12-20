<!-- Source: https://github.com/github/gh-stack/blob/v0.3.0/skills/gh-stack/references/commands.md -->

# Command behavior

`gh stack <command> --help` is the authoritative reference for flags and arguments. The `gh stack help <command>` syntax prints only the top-level help. This reference covers behavior that `--help` omits: preconditions, side effects, atomicity, and failure modes.

## Contents

- [init](#init)
- [add](#add)
- [push](#push)
- [submit](#submit)
- [link](#link)
- [sync](#sync)
- [rebase](#rebase)
- [view](#view)
- [checkout](#checkout)
- [unstack](#unstack)
- [merge](#merge)
- [Navigation](#navigation)

## init

The `init` command creates the stack and checks out the final branch in the argument list. A single `init` invocation can create a whole chain, such as `gh stack init auth api frontend`.

When another worktree already has the final existing branch checked out, adoption still succeeds. The command reports that owning worktree and leaves the invoking checkout unchanged.

`init` processes branch arguments from bottom to top and adopts existing branches. When the first branch does not exist, `init` creates it from trunk. For each later missing branch, `init` creates it from the branch immediately before it. `init` does not provide a separate adopt mode because branch existence decides whether to adopt or create. The `--base` flag selects a non-default trunk.

`init` also enables `git rerere`. Under a TTY, the first run in a repository prompts for confirmation. Configure `git config rerere.enabled true` beforehand to skip that prompt.

## add

- Run `add` from the top branch of the stack, or from trunk while the stack is empty. From any other branch, `add` exits `5` with `can only add branches on top of the stack`. Run `gh stack top` first.
- Without `-Am`, `add` does not modify the working tree. Staged and unstaged changes remain in the working tree on the new branch. Commit or stash first when the new branch needs a clean start.
- When the current branch does not have any commits yet (such as immediately after `init`), `add -Am` commits in place instead of creating a new branch. That behavior lets the first layer gain its initial commits before a second layer exists.
- The `-A` and `-u` flags are mutually exclusive, and both require `-m`.
- `add` can adopt an existing branch checked out in another worktree without changing checkouts. Commit and stage shortcuts fail before staging or modifying stack membership, and `add` never commits another worktree's files.

## push

The `push` command pushes every active (non-merged, non-queued) branch in one atomic multi-ref push using per-branch `--force-with-lease`.

Every ref update in that atomic push succeeds or fails together. The `push`, `submit`, `sync`, and `link` commands accept `--no-atomic` to allow partial updates. Any non-empty `GH_STACK_NO_ATOMIC` value (such as `1`) opts out of atomic pushes by default. Passing `--no-atomic=false` overrides that environment variable. A failed atomic push never retries non-atomically on its own.

`push` never creates or updates pull requests. Use `submit` to open or update pull requests.

## submit

The `submit` command pushes all active branches together. It then opens a pull request for each branch without one, targeting the first non-merged ancestor, and links the pull requests into a GitHub stack.

- By default, `submit` runs one atomic multi-ref push with per-branch `--force-with-lease` before starting the bottom-to-top pull request loop. That push still runs before the loop when opting out of atomicity. A failed push stops before creating or updating any pull request. Pull request and stack API calls are not atomic, and later API failures do not undo the push.
- `submit` cannot extend a fully merged stack. When every pull request in the current stack has already merged, `submit` forks the remaining unmerged branches into a new stack rooted at trunk on GitHub. The merged stack stays unchanged.
- With `--auto`, a branch with one commit uses that commit's subject as the pull request title and its body as the pull request body. A branch with multiple commits builds a title from the branch name by replacing hyphens and underscores with spaces. `submit` does not accept custom title or body flags. Edit titles and bodies afterward with `gh pr edit`.
- The `--open` flag marks both new and existing pull requests ready for review. Without `--open`, `submit` opens new pull requests as drafts.
- `submit` requires stacked pull requests on the repository. When the repository does not enable stacked pull requests, `submit` exits `9` in non-interactive mode. Under a TTY, `submit` offers to create ordinary unstacked pull requests instead.

## link

The `link` command creates or updates a stack on GitHub without storing local tracking state. Use `link` for branches that another tool manages. Linked worktrees share local tracking and do not require `link`.

- Pass arguments bottom to top as branch names or pull request numbers. For a numeric argument, `link` checks for a pull request number first and falls back to a branch name.
- `link` treats a numeric first argument as a stack number only when a stack with that number exists. In that case, `link` appends the remaining arguments to the top of that stack without repeating its existing pull requests, as in `gh stack link 7 feature-c`. `link` skips arguments already in the stack and rejects arguments that belong to a different stack.
- `link` pushes branch arguments automatically with a non-force push that runs atomically by default. It creates missing pull requests with auto-generated titles and chained bases, and updates existing pull requests that target the wrong base.
- Stack membership in `link` is strictly additive. `link` never removes a pull request from a stack.

## sync

The `sync` command runs these steps in order:

1. Fetch from the remote.
2. Reconcile with the GitHub stack. `sync` pulls down and appends pull requests added to the stack on `github.com`. On divergence in non-interactive mode, `sync` aborts (see [troubleshooting.md](troubleshooting.md)).
3. Fast-forward the trunk. `sync` skips this step when trunk is current and prints a warning when trunk has diverged.
4. Cascade-rebase when trunk moved, when a stack branch fast-forwarded from its remote, or when a branch does not contain its expected parent. `sync` handles merged pull requests automatically. On a conflict, `sync` restores every branch to its pre-rebase state and exits `3`.
5. Push all active branches, atomically by default.
6. Refresh pull request state from GitHub.
7. Sync the stack object by linking open pull requests into a stack additively when two or more pull requests exist. `sync` never opens pull requests. Use `submit` to open pull requests.
8. Prune local branches for merged pull requests only when a non-interactive invocation includes `--prune`.

`sync` updates affected clean worktrees automatically. Dirty, busy, or unavailable owning worktrees stop unsafe updates, and pruning skips branches checked out in other worktrees. Cascade rollback does not undo prior fetches or completed fast-forwards. Partial restoration failures keep recovery state intact.

## rebase

The `rebase` command pulls from the remote and cascade-rebases. Run `rebase` when `sync` reports a conflict or when only part of the stack needs a rebase.

- The `--upstack` flag rebases from the current branch to the top. Run this flag after editing a lower layer.
- The `--downstack` flag rebases from trunk to the current branch.
- The `--no-trunk` flag skips fetching and skips rebasing onto trunk. It aligns only stack branches with each other.
- Run `--continue` after staging conflict resolutions. Run `--abort` to restore every branch.
- `rebase` detects a merged pull request automatically and replays commits with `--onto` against the correct target. That replay prevents spurious conflicts after a squash merge.
- An attempt to start a rebase while another rebase is in progress exits `7`.
- `rebase` updates occupied branches inside their clean owning worktrees and uses the invoking worktree for unoccupied branches. Resolve and stage conflicts at the reported path. Both `--continue` and `--abort` can run from any linked worktree and operate on the recorded owning worktrees. `rebase` never auto-stashes changes, creates worktrees, or removes worktrees.

## view

- The `--json` flag writes machine-readable JSON to stdout. See [SKILL.md](../SKILL.md) for the schema.
- Bare `view` opens a full-screen TUI when stdout connects to a TTY, and prints static text when piped.
- The `--short` flag prints a compact one-line-per-branch summary without opening the TUI. That output formats data for human reading, while `--json` supports scripts and agents.
- `view` refreshes pull request state from GitHub on a best-effort basis. It does not fail when the GitHub API is unreachable.

## checkout

The `checkout` command accepts a stack number, pull request number, pull request URL, or branch name.

- A bare number resolves as a stack number first, then a pull request number, and finally a branch name.
- A stack number, pull request number, or pull request URL fetches from GitHub, pulls the branches, and configures the local stack.
- When a local stack already covers those branches with a different composition, `checkout` refuses to override it. Run `gh stack unstack --local` first, then retry.
- `checkout` relies on `remote.pushDefault` when a repository has several remotes.
- The `--print-path` flag requires an explicit target and never prompts. It prints a foreign owning worktree's path without switching checkouts, or checks out an unoccupied target in the current worktree before printing the current root. Without `--print-path`, targeting a branch checked out in another worktree returns a nonzero exit status instead of switching.

## unstack

The `unstack` command removes only the stack grouping. It never deletes pull requests or branches.

- Without an argument, `unstack` targets the active stack containing the current branch and removes it on GitHub and locally.
- With a stack number, `unstack` works from anywhere in the repository through the GitHub API whether or not local tracking exists. It also removes local tracking when present.
- The `--local` flag removes local tracking only and never contacts GitHub. Combining `--local` with a stack number that lacks local tracking returns an error.
- An unknown stack number exits `2`.

## merge

- Pass a pull request number to merge that pull request and every unmerged pull request below it in the stack. Pass a stack number to merge every unmerged pull request in that stack.
- The merge succeeds or fails as a single unit. When any pull request in the exact merge set cannot merge, GitHub does not merge any pull request in that set and reports the reason.
- Select the merge method with `--squash`, `--rebase`, `--merge`, or `--merge-method <method>`. Without a method flag, `merge` reuses the previous merge method.
- `merge` checks only basic pull request state (open and not a draft) before merging. `gh stack` does not support bypassing merge requirements for stacks.
- A merge queue on the base branch overrides direct merging. GitHub adds the stack to the queue instead of merging immediately. The merge queue selects the merge method and ignores any passed method flag with a warning. GitHub submits queued pull requests together, and the queue may merge them in separate groups.
- `gh pr merge` cannot merge a stack. Always run `gh stack merge`.

## Navigation

The `up`, `down`, `top`, `bottom`, and `trunk` commands always run non-interactively. Both `up` and `down` accept a count such as `gh stack up 3`. Movement stops at the stack bounds, and navigation from an active branch skips merged branches. Because of that skip, `bottom` checks out the lowest unmerged branch.

The `gh stack switch` command opens a selection menu and lacks a non-interactive path. Use the commands above instead.

All five navigation commands and explicit-target `checkout` support `--print-path`. On success, `--print-path` writes only an absolute raw path and a newline to stdout. Diagnostics print to stderr, and errors leave stdout empty. Check the exit status before using the path:

```bash
gscd() {
  local target
  target=$(gh stack "$@" --print-path) || return $?
  if [ -z "$target" ]; then
    printf '%s\n' 'gh stack returned an empty path' >&2
    return 1
  fi
  cd -- "$target"
}
gscd checkout auth
```

This helper is a user-defined Bash or Zsh function rather than a command that `gh-stack` installs. Never pass path output to `eval`.
