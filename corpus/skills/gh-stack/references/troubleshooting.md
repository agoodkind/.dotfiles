<!-- Source: https://github.com/github/gh-stack/blob/v0.3.0/skills/gh-stack/references/troubleshooting.md -->

# Troubleshooting and recovery

## Contents

- [Rebase conflicts (exit 3)](#rebase-conflicts-exit-3)
- [After a squash merge](#after-a-squash-merge)
- [Local and remote stacks have diverged](#local-and-remote-stacks-have-diverged)
- [Restructuring a stack](#restructuring-a-stack)
- [Branch belongs to several stacks (exit 6)](#branch-belongs-to-several-stacks-exit-6)
- [Driving stacks from another tool or worktree](#driving-stacks-from-another-tool-or-worktree)
- [Stack file is locked (exit 8)](#stack-file-is-locked-exit-8)
- [An interrupted modify session (exit 10)](#an-interrupted-modify-session-exit-10)

## Rebase conflicts (exit 3)

Both `rebase` and `sync` exit `3` on a conflict. The `sync` command restores every branch to its pre-rebase state first and does not leave any branch half-applied. The `rebase` command stops mid-flight and waits for resolution.

```bash
gh stack rebase
# exit 3: conflicted paths print to stderr
git add <resolved paths>
gh stack rebase --continue     # repeat if the next branch also conflicts
```

`gh stack rebase --abort` restores every branch in the stack rather than only the current branch.

Because `init` enables `git rerere`, Git replays a conflict resolution automatically when the same conflict appears on a higher branch. That replay helps when a low-stack change rebases across every branch above it. Without `rerere`, each affected layer may require manual conflict resolution.

## After a squash merge

A squash merge replaces a branch's commits with one new commit. Because the original commits no longer exist in trunk history, an ordinary rebase tries to replay them again.

`gh stack sync` detects a squash-merged branch automatically and rebases with `--onto` against the correct target while skipping the merged branch:

```bash
gh stack sync
gh stack view --json    # merged branch reports "isMerged": true, "state": "MERGED"
```

This case does not require manual steps. When the replay conflicts, `sync` restores every branch and exits `3`. Run `gh stack rebase` to stop at the conflict, resolve the files, and run `--continue` until complete. Run `gh stack sync --prune` to delete local branches for merged pull requests.

## Local and remote stacks have diverged

Divergence occurs when the local stack and the GitHub stack change in different ways. For example, an author adds local branches while someone adds a pull request to the stack on `github.com`.

In non-interactive mode, `sync` prints both chains, does not modify any branch, and exits `0` with `Sync aborted`. Exit code `0` in this case does not indicate that the sync ran. Check for `Sync aborted`, or run `gh stack view --json` and compare the chains.

Choose one of two resolution paths:

- To keep the remote version, drop local tracking and pull the stack from GitHub:

  ```bash
  gh stack unstack --local          # keeps the stack on GitHub
  gh stack checkout <stack-number>  # or a pull request number
  ```

- To keep the local version, remove the grouping on GitHub and recreate it from local state:

  ```bash
  gh stack unstack                  # removes the grouping; pull requests and branches survive
  gh stack init --base main branch-1 branch-2  # substitute the trunk and desired branch order
  gh stack submit --auto
  ```

Neither path deletes pull requests or branches. Merged or queued pull requests remain stacked on GitHub, while successful unstacking removes local tracking. When every pull request is locked, GitHub rejects the operation and `gh stack` keeps local tracking. Pass `--local` to remove only local tracking.

## Restructuring a stack

`gh stack` does not provide a non-interactive reorder, rename, or removal command. An `add` invocation from the wrong branch may suggest `gh stack modify`, which is TUI-only. Tear down the stack and rebuild it instead:

```bash
gh stack unstack                       # removes local tracking and the GitHub grouping
# Rename or drop branches, and rewrite ancestry as needed.
gh stack init --base main branch-1 branch-2 branch-3
gh stack submit --auto                 # re-link on GitHub
```

Because `init` adopts existing branches, the rebuild reuses them rather than creating new ones. Existing pull requests survive. Once Git ancestry matches the new order, `submit` updates pull request base branches and re-links the stack on GitHub.

Changing stack metadata does not change Git ancestry. Reorder commits first, then rebuild the stack. For example, reorder `main <- models <- migration <- ui` into `main <- migration <- models <- ui`:

```bash
old_models=$(git rev-parse models)
old_migration=$(git rev-parse migration)
git rebase --onto main "$old_models" migration
git rebase --onto migration main models
git rebase --onto models "$old_migration" ui
gh stack unstack
gh stack init --base main migration models ui
```

The first rebase moves migration-only commits onto trunk. The second rebase replays model commits above `migration`. The third rebase replays UI-only commits above `models`. Save the old boundary commit SHAs before moving any branch. For a different reorder, identify each layer's commit range with `git log <old-parent>..<branch>`, then replay those ranges from bottom to top.

## Branch belongs to several stacks (exit 6)

Commands exit `6` when the current branch cannot identify a single stack, typically because it is the trunk of more than one stack. `gh stack` does not provide a flag to disambiguate.

```bash
gh stack checkout <a-branch-unique-to-the-intended-stack>
```

Rerun the command after switching. Commands that take an explicit stack number (such as `merge 7` or `unstack 7`) avoid this error because they do not infer the stack from the current branch.

## Driving stacks from another tool or worktree

`gh stack link` creates and updates stacks through the GitHub API without writing local tracking state. Use `link` when `jj`, Sapling, `git-town`, or another external workflow manages branches outside `gh-stack`'s local catalog. Linked worktrees work natively because they share `<common-dir>/gh-stack` and do not require `link`.

```bash
gh stack link branch-a branch-b branch-c        # bottom to top
gh stack link --base develop --open a b c       # non-default trunk, ready for review
gh stack link 10 20 30                          # by pull request number
gh stack link 7 feature-d                       # append to existing stack #7
```

Because `link` does not write local state, local navigation commands (`up`, `down`, `top`, `bottom`) cannot navigate the resulting stack. Run `gh stack checkout <stack-number>` when local tracking becomes necessary later.

`gh stack` requires Git 2.36 or newer. It consolidates legacy worktree catalogs automatically only when their definitions agree or stay disjoint, and preserves the original files. On migration conflicts, reconcile the reported source definitions rather than picking the newest file. Finish legacy operations in their original worktree first, and do not mix old and new `gh-stack` writers in one clone.

Navigation never takes over another worktree's checkout. Pass `--print-path` with an explicit target, check the exit status, and change directory to the quoted output. Both `rebase` and `sync` update only affected clean owning worktrees. Commit or stash manually when an owning worktree is dirty. `gh-stack` never auto-stashes changes, creates worktrees, or removes worktrees.

For `git init --separate-git-dir` repositories, `gh-stack` supports main-worktree invocation and existing absolute or relative `core.worktree` backlinks, including settings in the main `config.worktree`. The sole discovery caveat occurs during invocation from a linked worktree when the repository lacks a main-worktree backlink. When a required main owner cannot resolve, `gh-stack` prints guidance to run from the main worktree or supply the backlink while unaffected worktrees continue. Never navigate to an administration directory or guess its checkout. `gh-stack` reads existing backlinks without adding a private registry or changing Git configuration.

## Stack file is locked (exit 8)

Another `gh stack` process owns either the short catalog lock (`<common-dir>/gh-stack.lock`) or the clone-wide mutation lock (`<common-dir>/gh-stack-operation.lock`). Wait and retry while read-only views remain available. Do not delete lock files to bypass coordination. Shared recovery journals continue guarding paused operations after their process lock releases.

## An interrupted modify session (exit 10)

`gh stack modify` is TUI-only, and agents must never invoke it. When another person leaves a repository in an interrupted modify state, restore it:

```bash
gh stack modify --abort
```

The `submit` command also detects a pending modify state. Under a TTY, `submit` asks before overwriting the matching stack on GitHub with local state. An unrelated stack cannot consume or clear that journal.

Although `modify` supports stacks distributed across worktrees, agents must still avoid launching its TUI. Renames, fold-down cherry-picks, and rebases execute in the affected clean owning worktrees, while unoccupied branches switch in the invoking worktree. Drop and fold actions preserve their source branches and worktrees. Resolve and stage conflicts in the worktree that the conflict reports, then run `modify --continue` from any linked worktree. A later conflict can occur in a different owning worktree. The `modify --abort` command reverses owner-local renames, restores only refs that the operation modified, deletes only refs proven to come from the operation, and never deletes worktrees. Missing owners, externally changed refs, or save failures preserve the recovery journal.
