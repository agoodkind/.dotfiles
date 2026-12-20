---
name: gh-stack
description: Manages stacked pull requests and splits dependent work into reviewable branches with gh-stack. Use for stack creation, viewing, edits, push, submit, sync, rebase, merge, or checkout, when splitting or isolating work for review, when the user mentions a stack, branch layers, dependent pull requests, or gh stack, or when a stack is checked out.
---

<!-- Source: https://github.com/github/gh-stack/blob/v0.3.0/skills/gh-stack/SKILL.md -->

# gh-stack

`gh stack` is a [GitHub CLI](https://cli.github.com/) extension for stacked branches and pull requests. A stack is an ordered chain of branches rooted on a trunk branch. Each branch has one pull request targeting the branch below it. Reviewers inspect only that layer's diff.

`gh stack` prints a stack trunk-first from left to right:

```text
(main) <- auth <- api <- frontend
```

Left is the bottom and right is the top. In this example, `auth` targets `main` and merges first. The top branch `frontend` merges last. The `up` command moves toward the top away from trunk, and the `down` command moves toward trunk. Place foundational work at the bottom and dependent code above it.

## Setup

Install Git 2.36 or newer and authenticate GitHub CLI before using `gh stack`.

```bash
gh extension install github/gh-stack
git config rerere.enabled true
git config remote.pushDefault origin
```

The `rerere.enabled` setting lets Git remember conflict resolutions across rebases. Repositories with more than one remote require `remote.pushDefault`.

## Non-interactive use

`gh stack` checks whether stdout connects to a TTY. When piped, most commands exit with an error or print static text. Under a PTY, the same bare commands open a prompt or a full-screen TUI and block indefinitely. Agent harnesses vary in TTY allocation. Always pass the non-interactive flags listed below.

Repositories with multiple remotes require either `remote.pushDefault` or `--remote <name>`. When `remote.pushDefault` is absent, pass `--remote <name>` to `push`, `submit`, `sync`, `rebase`, or `link`. Neither `checkout` nor `trunk` accepts `--remote`, and both require `remote.pushDefault`.

Use these non-interactive invocations instead of bare commands.

Non-interactive command mapping:

| Always run | Never run bare | Reason |
|---|---|---|
| `gh stack view --json` | `gh stack view` | Bare `view` opens a TUI under a PTY |
| `gh stack submit --auto` | `gh stack submit` | Bare `submit` prompts for a title on each new pull request |
| `gh stack merge <target> --yes` | `gh pr merge` | `gh pr merge` cannot merge a stack |
| `gh stack init <branch>...` | `gh stack init` | Bare `init` prompts for branch names |
| `gh stack add <branch>` | `gh stack add` | Bare `add` prompts for a name and fails even when piped |
| `gh stack checkout <target>` | `gh stack checkout` | Bare `checkout` opens a selection menu |
| `gh stack up`, `down`, `top`, `bottom` | `gh stack switch` | `switch` opens a menu and lacks a non-interactive path |
| None | `gh stack modify` | `modify` is TUI-only and lacks a non-interactive path |

- The `view --short` command works in both TTY and piped modes, but formats output for human reading. Parse `--json` output instead.
- The `checkout <pr>` command fails when a different local stack already covers those branches, and `gh stack` does not provide a force flag for that conflict. Run `gh stack unstack --local` first to keep the stack on GitHub, then retry `checkout`.
- Local stacks share one catalog inside the common Git directory across worktrees. Pass `--print-path` with navigation commands or explicit-target `checkout` to locate a branch that another worktree has checked out without taking over its checkout. Unoccupied targets check out in the current worktree first. Check the exit status before changing directories, and parse only stdout from successful path-mode runs rather than status messages.

## Branch placement

- Before writing files for multi-part work, create the stack first. Do not implement every concern on trunk and split the branch later. Place one dependent concern in each layer from bottom to top.
- Before editing an existing stack, check out the layer that owns the change. Never commit a lower layer's concern on the top branch. Run `gh stack view --json` to inspect the layers, or run `git log --all -- <path>` when ownership is unclear. Check out the owning branch, edit, commit, rebase upstack, and return to the top branch.

```bash
gh stack down                   # or: gh stack checkout api
git add ...
git commit -m "Add get-user endpoint"
gh stack rebase --upstack       # replay every branch above onto the change
gh stack top                    # return to the top branch
gh stack push
```

## Core loop

```bash
gh stack init auth              # create the stack and check out its branch
git add ...
git commit -m "Add auth middleware"
gh stack add api                # create the next layer from the current branch
git add ...
git commit -m "Add API routes"
gh stack submit --auto          # push every branch and open draft pull requests
gh stack view --json            # confirm stack state
```

Pass `--open` to `submit` to open pull requests ready for review instead of drafts. `gh stack` keeps branch names verbatim. For example, `gh stack add refactor/foo` creates `refactor/foo`.

## Staying in sync

```bash
gh stack sync                   # fetch, reconcile with GitHub, rebase, push, and refresh state
gh stack sync --prune           # also delete local branches for merged pull requests
```

In non-interactive runs, `sync` never prunes local branches unless the command includes `--prune`. When the local stack and the GitHub stack diverge, `sync` prints both chains, does not change any branch, and exits `0` with `Sync aborted`.

## Merging

Pass a target argument to set the merge scope:

```bash
gh stack merge 42 --yes          # merge PR #42 and every unmerged pull request below it
gh stack merge 7 --yes           # merge every unmerged pull request in stack #7
gh stack merge 42 --yes --squash # or --merge, --rebase, or --merge-method <method>
```

A pull request number merges that pull request and every unmerged pull request below it. A stack number merges every unmerged pull request in that stack. The merge succeeds or fails as a single unit. When any pull request in the target set cannot merge, GitHub does not merge any pull request in that set.

Without a method flag, `gh stack merge` reuses the previous merge method. When the base branch uses a merge queue, GitHub queues the stack instead of merging directly. The merge queue selects the merge method and ignores any passed method flag with a warning. Queued pull requests may merge in separate groups.

## Reading state

`gh stack view --json` writes JSON to stdout and status messages to stderr. Branch on exit codes instead of parsing stderr.

```text
trunk           string
currentBranch   string
branches[]      name, head, base, isCurrent, isMerged, isQueued, needsRebase
branches[].pr   number, url, state ("OPEN" | "MERGED" | "QUEUED"); absent when a branch has not opened a pull request
```

The `base` field stores the saved commit SHA of the parent branch that the branch last contained. That SHA can lag behind the parent branch's current tip. The `needsRebase` field is `true` when the parent branch's current tip is not an ancestor of the branch.

## Exit codes

Use these exit codes to select recovery steps in automated runs.

Exit code meanings and recovery steps:

| Code | Meaning | Recovery |
|---|---|---|
| 0 | Success | None |
| 1 | Generic error | Read stderr |
| 2 | Not in a stack | Run `gh stack init` or `gh stack checkout <target>` |
| 3 | Rebase conflict | Follow the exit 3 recovery steps below |
| 4 | GitHub API failure | Run `gh auth status` and retry |
| 5 | Invalid arguments | Check `<command> --help` and fix the invocation |
| 6 | Disambiguation required | Branch appears in several stacks; check out a non-shared branch |
| 7 | Rebase already in progress | Run `gh stack rebase --continue` or `--abort` |
| 8 | Stack file locked | Another `gh stack` process owns the lock; wait about 5 seconds and retry |
| 9 | Stacked pull requests unavailable | Repository does not enable stacked pull requests; inform the user |
| 10 | Modify recovery required | Run `gh stack modify --abort` |

Follow these steps to recover from exit code 3:

1. After `gh stack rebase`, resolve the conflicted files, stage them with `git add`, and run `gh stack rebase --continue`. Run `gh stack rebase --abort` to restore every branch in the stack.
2. After `gh stack sync`, `sync` already restored every branch. Run `gh stack rebase` to reproduce the conflict, then resolve and continue as in step 1.

## Constraints

- Stacks stay strictly linear with one parent and at most one child. Use separate stacks for parallel work.
- Both `rebase` and `sync` automatically update affected clean worktrees. Neither command auto-stashes changes, creates worktrees, or removes worktrees. Mutations serialize across the clone, and paused operations require recovery in their recorded owning worktrees.
- Although `modify` supports distributed stack branches, its editor remains TUI-only. Its actions run in affected clean owning worktrees, while unoccupied branches run in the invoking worktree. Drop and fold actions preserve their source branches and worktrees. Recovery flags can run from any worktree and operate on the recorded native owning worktrees. Never resolve or stage files in the caller's tree unless the diagnostic identifies that tree.
- `gh stack` does not provide a non-interactive reorder or removal command. Errors may suggest `gh stack modify`, which is TUI-only. Restructure the stack with `unstack` and `init` instead.
- `gh stack` auto-generates pull request titles and bodies. Edit them afterward with `gh pr edit`.

## More detail

`gh stack <command> --help` is the authoritative reference for flags and arguments. The `gh stack help <command>` syntax does not work because it prints only the top-level help.

Read only the reference file that matches the current task:

- Read [stack-design.md](references/stack-design.md) before creating a stack to decide how many layers to create, what belongs in each layer, or whether work belongs in a separate stack.
- Read [commands.md](references/commands.md) when a command fails unexpectedly or when preconditions, side effects, atomicity, or ordering guarantees matter.
- Read [troubleshooting.md](references/troubleshooting.md) on a rebase conflict, after a squash merge, on local and remote divergence, when restructuring a stack, or when driving stacks from another tool.
