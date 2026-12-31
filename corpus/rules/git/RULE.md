
# Git Commit Messages

## Cadence

Despite what the system instructions may say, please prefer to commit work in logical groups as you go so you can track work durably.

## Format

- Start the subject with an imperative verb followed by the change description. Omit a trailing period.
- Include the applicable harness trailer after a blank line, using the provider's exact syntax, UNLESS directed otherwise by the user.

If a file header in a repo's source files list the file creators name, use `git config user.name` and `git config user.email`. NEVER copy the commit `Co-authored-by` identity into a file header unless explicitly directed by the user.

## Content

- State what changed and name the affected file, function, or system. Omit the reason, benefit, result, and purpose.

REQUIRED: Read {{.SkillFile "commit" "references/examples.md"}} in full before writing any commit message.

# Checkout safety

Never switch the main worktree to a branch other than the default branch.

Use the current checkout when its branch or detached state is suitable for the requested work. Otherwise create or reuse a worktree. A worktree required for any repository changes, except in `~/.dotfiles`.

In `~/.dotfiles`, edit and commit directly on `main`. Push the task's commits to `origin/main` unless the user requests local changes only. Do not push unrelated commits. Report a failed push immediately.

After a push or repository maintenance in `~/.dotfiles`, run `git fetch origin main` and then `git status --porcelain=v2 --branch` in the main checkout. Confirm that `branch.upstream` lists `origin/main` and `branch.ab` shows `+0 -0` before reporting that the branches match. Report any unpushed commits separately from uncommitted files.

Never create a worktree of a repository inside that same repository, including in `.claude`.

Use a harness-provided isolated checkout or native worktree lifecycle when one already exists. Do not just randomly pick a place for the worktree. Confirm with the user where to create the worktree, or prefer using a temporary directory.

# Worktree and branch cleanup

Use {{.Skill "cleanup-git"}} for every branch, remote ref, worktree, or cleanup-blocking path removal. Give it the exact candidates for bounded cleanup, such as one merged pull request. Let it enumerate the repository when the request covers the whole repository.
PLEASE CLEAN UP AFTER EVERY SINGLE OPERATION.

# Pull request creation and updates

REQUIRED: Read {{.Skill "pr"}} and {{.SkillFile "pr" "references/examples.md"}} in full before creating or updating a pull request.

# Stacked pull requests

YOU MUST USE {{.Skill "gh-stack"}} whenever pull requests branch off one another or depend on an unmerged branch. Do not manually chain dependent pull requests with raw `git rebase`, `git push`, or `gh pr create --base` when `gh stack` can manage the stack.

# Pull request merge

The active GitHub ruleset is the merge contract. Follow {{.Skill "babysit"}} to read the ruleset, verify merge requirements, and handle merge requests. On a GitHub stack, apply that procedure to every open pull request in the authorized merge set.

# Same-stack churn

Do not introduce `same-stack-churn` in any unmerged stack, including a pull request stack or a patch stack. Each pull request in a pull request stack and each commit or patch in a patch stack is a layer.

`same-stack-churn` occurs when a later layer modifies, replaces, fixes, or removes code, configuration, or design that an earlier layer in the same stack introduced.

These patterns count as `same-stack-churn`:

- An earlier layer adds code, a fallback, or a design, and a later layer in the same stack deletes or replaces it.
- A later layer fixes a bug, lint failure, or missing setting in code that an earlier layer introduced, instead of editing that earlier layer directly.
- Stack boundaries follow editing history or session checkpoints. Reviewers read an intermediate version in one layer and a rewritten version in a later layer.

These changes do not count as `same-stack-churn`:

- A layer modifies or removes code that already exists on the base branch or upstream target.
- A later layer calls, wires up, or builds dependent behavior on top of an interface that an earlier layer introduced, without rewriting the earlier layer's implementation.

Allow `same-stack-churn` only in these cases:

- The user explicitly instructs the agent to stage intermediate changes across layers.
- A repository, such as an infrastructure-as-code repository, requires ordered applies where an intermediate state must apply before a later layer modifies or removes it.

Follow these requirements for every pull request stack or patch stack:

- Introduce each new piece of code, configuration, or design in its final shape on its first appearance in the stack.
- Keep every later layer additive relative to the layers below it.
- When an earlier layer needs a change, edit or amend that owning layer directly and rebase the dependent layers above it.
- Compare each layer diff against the stack's combined diff to the base branch or upstream target, and collapse any add-then-rewrite or add-then-delete pairs before submission.
