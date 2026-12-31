
# Pull request babysit

Get this PR to a merge-ready state. Run the verification commands below, fix what is in scope, and loop until every ruleset requirement is satisfied. Babysit alone stops at merge-ready. Merge, terminal cleanup, and unresolved handoff run only when the sections below say to.

Follow {{.Rule "git"}} for fetches, branch comparisons, signed commits, worktree safety, and the merge contract. Use {{.Skill "cleanup-git"}} for every branch and worktree removal. Use the upstream {{.Skill "gh-stack"}} for a confirmed dependent pull request stack. Run this full loop on every open pull request in that stack, including step 2.

## 1. Identify the PR and read merge state

Derive `owner/repo` from `gh repo view --json nameWithOwner` or from the PR JSON.

```shell
gh pr view --json number,headRefName,baseRefName,mergeable,mergeStateStatus,reviewDecision,statusCheckRollup,isDraft
```

If `isDraft` is `true`, mark the PR ready for review before anything else. A draft PR cannot be merged.

```shell
gh pr ready
```

A draft also shows `mergeStateStatus` of `DRAFT`. A `gh pr ready` run lets the real merge state surface. Automated reviewers like Copilot and Bugbot do not comment on draft PRs by default. That ready state is what triggers the review comments this loop then triages.

## 2. Read the merge contract before a CI wait

Read the active GitHub ruleset for the PR base branch before a CI wait. Run both `gh ruleset check` and the GraphQL query in this section on every pass. Derive the repository and base branch from the target PR:

```shell
gh pr view --json baseRefName
```

Type the `baseRefName` value in place of `<base-branch>`.

```shell
gh ruleset check <base-branch>
```

`gh ruleset check` prints the rules that apply to `<base-branch>`. The branch name does not need to exist.

```shell
gh api --paginate "repos/{owner}/{repo}/rules/branches/<base-branch>"
```

`gh api` substitutes `{owner}` and `{repo}` from the current repository. `--paginate` follows pages after the first 30 results. The branch rules request returns every active rule that applies to `<base-branch>`, including rules configured on the repository or the organization.

List every ruleset with the rules and checks nested inside it:

```graphql
{
  repository(owner: "OWNER", name: "REPO") {
    rulesets(first: 100, includeParents: true) {
      pageInfo { hasNextPage endCursor }
      nodes {
        databaseId
        name
        enforcement
        target
        source { __typename }
        conditions { refName { include exclude } }
        rules(first: 100) {
          pageInfo { hasNextPage endCursor }
          nodes {
            type
            parameters {
              ... on BranchNamePatternParameters { name negate operator pattern }
              ... on CodeCoverageParameters { maxCoverageDrop minimumCoverage }
              ... on CodeQualityParameters { severity }
              ... on CodeScanningParameters {
                codeScanningTools { alertsThreshold securityAlertsThreshold tool }
              }
              ... on CommitAuthorEmailPatternParameters { name negate operator pattern }
              ... on CommitMessagePatternParameters { name negate operator pattern }
              ... on CommitterEmailPatternParameters { name negate operator pattern }
              ... on CopilotCodeReviewParameters { reviewDraftPullRequests reviewOnPush }
              ... on FileExtensionRestrictionParameters { restrictedFileExtensions }
              ... on FilePathRestrictionParameters { restrictedFilePaths }
              ... on MaxFilePathLengthParameters { maxFilePathLength }
              ... on MaxFileSizeParameters { maxFileSize }
              ... on MergeQueueParameters {
                checkResponseTimeoutMinutes
                groupingStrategy
                maxEntriesToBuild
                maxEntriesToMerge
                mergeMethod
                minEntriesToMerge
                minEntriesToMergeWaitMinutes
              }
              ... on PullRequestParameters {
                allowedMergeMethods
                dismissStaleReviewsOnPush
                dismissalRestriction { allowedActors enabled }
                requireCodeOwnerReview
                requireLastPushApproval
                requiredApprovingReviewCount
                requiredReviewThreadResolution
                requiredReviewers { filePatterns minimumApprovals reviewerId }
              }
              ... on RequiredDeploymentsParameters { requiredDeploymentEnvironments }
              ... on RequiredStatusChecksParameters {
                doNotEnforceOnCreate
                strictRequiredStatusChecksPolicy
                requiredStatusChecks { context integrationId }
              }
              ... on TagNamePatternParameters { name negate operator pattern }
              ... on UpdateParameters { updateAllowsFetchAndMerge }
              ... on WorkflowsParameters {
                doNotEnforceOnCreate
                workflows { path ref repositoryId sha }
              }
            }
          }
        }
      }
    }
  }
}
```

Type the repository owner in place of `OWNER` and the repository name in place of `REPO`. When `pageInfo.hasNextPage` is true, run the query again and type the printed `endCursor` into `after` on that connection.

Rulesets with enforcement `EVALUATE` or `DISABLED` do not gate merge.

Parse the branch rules response:

- Read required check names from `required_status_checks.parameters.required_status_checks`.
- Read approval count, code-owner approval, last-push approval, and thread resolution from `pull_request.parameters`.
- Check other active requirements, including commit signatures and required deployments, when returned.

Parse each GraphQL rule:

- Read `type` and every selected `parameters` field.
- Read required check names from `requiredStatusChecks.context` when `type` is `REQUIRED_STATUS_CHECKS`.
- Read approval count, code-owner approval, last-push approval, and thread resolution from the `PULL_REQUEST` parameters.
- Read a null `parameters` value from `type`, including `REQUIRED_SIGNATURES`.

Required reviewer checks and approvals come from the active ruleset; this skill does not add reviewer completion requirements.

Required review threads, approvals, code-owner review, last-push approval, draft state, and conflicts block merge independently of check runs. Fix those during the first CI run.

`gh pr checks` and `statusCheckRollup` are not the ruleset. Compare them to the required check names after the ruleset read.

`mergeStateStatus` of `BLOCKED` is a summary of those ruleset gates. It is not a request for `--admin`.

## 3. Resolve merge conflicts

Resolve merge conflicts while preserving intent on both the PR branch and the base branch. If intents truly conflict, abort the merge and ask the user for clarification before continuing.

If `mergeStateStatus` is `BEHIND`, update the branch from base before re-checking CI. Another PR may have already fixed a failing check. Follow {{.Rule "git"}} for safe base and worktree handling. For a dependent stack, run `gh stack rebase --upstack` from the lowest affected branch's owning worktree. Resolve conflicts in the reported worktree and resume with `gh stack rebase --continue`. Verify every rewritten commit signature under the Git rule before `gh stack submit --auto`.

## 4. Triage inline review comments

Inline diff comments are separate from PR timeline comments.

List inline comments. The PR number is not a `gh api` placeholder.

```shell
gh pr view --json number
```

Type the `number` value in place of `<number>`.

```shell
gh api "repos/{owner}/{repo}/pulls/<number>/comments"
```

Read thread resolution state and stable thread IDs with GraphQL:

```graphql
{
  repository(owner: "OWNER", name: "REPO") {
    pullRequest(number: PR_NUMBER) {
      reviewThreads(first: 100) {
        nodes {
          id
          isResolved
          isOutdated
          path
          line
          comments(first: 10) {
            nodes { body author { login } }
          }
        }
      }
    }
  }
}
```

Filter to unresolved threads first. Read only each comment body and the minimum location needed to act. Do not dump the full JSON payload.

Automated reviewers (Copilot, Bugbot) re-comment on every push. Thread triage is recurring, not one-time. Each new push can add threads that block merge while `required_review_thread_resolution` is active. Re-read unresolved threads on every babysit loop.

Do not delay a verified review fix to avoid restarting CI or triggering another automated review pass. A local fix that has not been published cannot receive CI or reviewer feedback. Prompt publication is part of the babysit loop. Use the repository-specific push command from local instructions when publishing.

Validate automated review bot comments against the current code, requirements, and relevant checks. Fix valid findings. When a finding is proven wrong, reply with the evidence and resolve the thread. Investigate uncertain findings before resolving them.

## 5. Resolve threads once addressed

After a requested change is made, locally verified, and pushed, resolve the thread with GraphQL. REST has no resolve endpoint. Use the `PRRT_...` thread `id` from `reviewThreads`, not a comment ID.

Reply first when a short explanation helps:

```graphql
mutation {
  addPullRequestReviewThreadReply(input: {
    pullRequestReviewThreadId: "PRRT_..."
    body: "Fixed in <commit>."
  }) { comment { id } }
}
```

Then resolve:

```graphql
mutation {
  resolveReviewThread(input: {threadId: "PRRT_..."}) {
    thread { id isResolved }
  }
}
```

Resolve fixed, superseded, or disproven findings autonomously after verifying the current code and relevant checks. Reply with evidence before resolving a disproven finding. When `required_review_thread_resolution` is active in the ruleset, every required thread must be resolved before merge.

After a push, reply, or thread resolution, re-read reviews, `reviewDecision`, review threads, checks, `mergeable`, and `mergeStateStatus`. Use the active GitHub ruleset to determine required checks and approvals. Wait for reviewer completion only when it is necessary to satisfy an active ruleset requirement. A reply or thread resolution does not create an additional reviewer requirement. An unavailable reviewer blocks merge only when an active ruleset requirement remains unsatisfied.

## 6. Fix CI within PR scope

Fix CI failures caused by changes within this PR's scope. Publish each scoped CI or review-thread fix as soon as it is locally verified, then re-run `gh pr checks`. Use the repository-specific push workflow from local instructions. Include every unresolved thread already present in the same push as any CI fix. Do not wait for comments that have not been posted yet.

Never edit CI workflows or unrelated code just to make failures pass. Report back when that would be required.

## 7. Loop until merge-ready

After each push, reply, or thread resolution, re-run steps 1 through 6 until the PR is merge-ready. Verify these conditions against the active ruleset:

- Required status checks are green.
- `reviewDecision` satisfies the ruleset approval count and code-owner requirements.
- Required review threads are resolved when `required_review_thread_resolution` is active (re-check each loop).
- `mergeable` is not blocked by conflicts.
- Every other active requirement, including signatures and deployments when required, is satisfied.

When merge-ready, stop and report that the PR is ready to merge: required checks green, review decision satisfied, and required threads resolved. When not merge-ready yet, report checks, review decision, unresolved threads, and what still blocks merge. Do not arm auto-merge or merge unless the user explicitly asks (see section 8).

When the session is ending and the PR is not merge-ready or terminal, run section 10 before stopping.

## 8. Merge when the user asks

Run this section only when the user explicitly asks to merge (for example "merge", "land", "ship", or "babysit and merge").

Treat that request as merge authorization for the specified pull request. Preserve the authorization across turns and routine CI or review repairs. Complete the required work and merge without requesting a second approval. Ask only when the requested pull request or merge scope changes and the existing authorization does not cover the action.

Section 7 requirements are satisfied, or only CI time remains with no real failure and threads resolved.

### Admin bypass authorization

Treat an explicit `admin merge` or `admin bypass` request as authorization to use `--admin` for the specified pull request. Preserve that authorization across turns and retries within the requested scope. A request for a normal merge does not authorize an admin bypass. Do not infer bypass authorization from urgency, available administrator rights, or an unrelated pull request.

Finish remaining in-scope work before using an authorized admin bypass. Never ask for bypass authorization if the user has not explicitly asked for it.

### Merge paths

For a dependent stack, inspect `gh stack view --json` and confirm the exact authorized merge set. Finish steps 1 through 7 for every targeted pull request before running `gh stack merge <target> --yes` with the repository-approved method flag, such as `--squash` or `--merge`. The CLI resolves a numeric target as a stack number before trying it as a pull request number. Read the GitHub stack for that number and confirm that the resolved merge set matches the authorized pull requests. Use a pull request number for a partial merge only after the stack lookup confirms that no stack has that number. Stop on a lookup failure or a conflicting stack instead of merging a different set. A merge queue may select the method and merge the requested pull requests later. Confirm each targeted pull request shows `MERGED` before cleanup. Do not substitute `gh pr merge` or infer stack bypass support from standalone `--admin`.

A standalone pull request uses `gh pr merge --merge` or `--squash` per repository policy when fully green. Use `gh pr merge --auto` only for a standalone pull request when the sole blocker is CI time.

An authorized admin merge of a standalone pull request uses `gh pr merge --admin` with the repository's allowed merge method.

Loop `gh pr view --json state` until `state` is `MERGED` or superseded `CLOSED` (see section 9). When auto-merge is armed, keep triaging new review threads on each loop.

When merge completes or the PR is superseded, run section 9.

## 9. Clean up after merged, superseded, or when the user asks

Run after section 8 completes, when babysit discovers the PR is already terminal, or when the user explicitly asks to clean up (even if the PR is still open).

Cleanup runs for `MERGED` (normal land). Cleanup also runs for `CLOSED` with no `mergedAt` when the work was superseded (another PR landed the same changes, or the user confirmed that the closed pull request branch is obsolete). Cleanup also runs when the user explicitly asks to clean up branches or the worktree (for example "clean up", "remove the worktree", "done here").

Detect terminal PR state with:

```shell
gh pr view --json state,mergedAt,headRefName,baseRefName
git worktree list
```

Record `headRefName`, feature worktree path (if any), PR `state`, and which checkout owns trunk (`git worktree list`).

For every pull request, invoke {{.Skill "cleanup-git"}} with the pull request branch, its local and remote refs, and its worktree as the bounded candidate set. The skill discovers each blocking path with `git status --porcelain --ignored` and adds it to that bounded set. It classifies ignored paths instead of treating a nonempty status as a keep verdict. It preserves the remote branch while the pull request is open unless the user explicitly abandons the pull request.

For a stack, pass only terminal branches and their worktrees as cleanup candidates. Do not use `gh stack sync --prune` to skip the cleanup review.

Reconcile trunk once after cleanup from the checkout that owns trunk (never from a feature worktree):

```shell
git -C <trunk-worktree> fetch origin
git -C <trunk-worktree> merge --ff-only origin/<trunk>
```

Do not `git update-ref refs/heads/<trunk>` when trunk is checked out elsewhere.

Immediately before the final report, refresh the PR and its reviews from GitHub:

```shell
gh pr view <number> --repo <owner>/<repo> --json state,mergedAt,headRefOid,reviewDecision,statusCheckRollup
gh api --paginate "repos/<owner>/<repo>/pulls/<number>/reviews"
```

Use the newest check attempt for each check name, GitHub App, and reviewed commit. Read the latest review assessment before reporting an AI review as complete or unfinished. Provider errors in an earlier attempt do not establish the final outcome. When reassessment completes the review, report the recovered result. If the refresh fails, state that the current review status could not be verified.

Report: PR URL(s), branches deleted (remote/local), trunk commit after reconcile, worktree removed (or skipped and why), and the freshly verified review status when relevant.

## 10. Session end with no resolution

Run when the babysit session is ending and the PR is not terminal: not `MERGED`, not superseded `CLOSED`, and not merge-ready with a clear path forward. Typical signals: context compaction, the user says they are stopping for now, or an agent turn limit is imminent.

Preserve recoverable state in git and durable memory, then remove the feature worktree. Do not delete the PR branch on remote or local in this path. The work is still in flight.

Capture git state in the feature worktree:

- If the tree is dirty, commit WIP on the PR branch with a message like `babysit handoff WIP` (stage only in-scope files; no `git add .`).
- Create a backup ref under `refs/backup/` only (never `refs/heads/`), matching the split-to-prs convention:

```shell
git update-ref "refs/backup/babysit-$(git branch --show-current | tr / -)-$(date +%s)" HEAD
```

- Push the PR branch and the backup ref to `origin` when the branch has not been pushed or the backup should survive locally-only loss:

```shell
git push -u origin HEAD
git push origin "refs/backup/babysit-..."
```

Record durable memory so a future session can resume without relying on the compaction summary. Write one handoff block with: repo, PR number and URL, branch name, worktree path, last known blockers (CI, threads, conflicts), backup ref name, and the next concrete babysit step.

| Host capability | Action |
| --- | --- |
| Cursor (`cursor_dialog` available) | Upsert a user rule titled `Babysit handoff: <owner/repo> PR #<n>` with the handoff block as `content`. List existing rules first; `update` when the title matches, otherwise `add`. |
| Cursor memory unavailable | State once that durable memory could not be saved; point the user at the backup ref and PR URL for manual recovery. |
| Other agents | The pushed branch, backup ref, and clyde transcript (per {{.Skill "reorient"}}) are the durable record; include the handoff block in the final user-visible report. |

Clean up the feature worktree only (branches stay):

```shell
git worktree remove <path>
```

Use `--force` only when the tree is dirty after the WIP commit step failed and the user approved.

Report: PR URL, branch name, backup ref, whether memory was saved, worktree path removed, and the single next step for the next babysit session.
