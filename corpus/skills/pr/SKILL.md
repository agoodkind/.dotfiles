
# Create Or Revise Pull Request

YOU MUST USE THIS SKILL WHEN CREATING OR UPDATING A PULL REQUEST.

REQUIRED: Read [references/examples.md](references/examples.md) and [references/style-examples.md](references/style-examples.md) in full before drafting any pull request.

REQUIRED: Lead with the goal, explain what already works, then say exactly what the PR adds and when it takes effect.

Apply the prose and reference guidance when creating or revising a pull request. Run the GitHub workflow below when creating or revising a pull request.

Use this workflow when the user asks to create, update, reword, or review a pull request description. Follow the steps in order. Do not skip the existing-PR check unless the user explicitly asks for a drafting-only exercise.

Follow {{.Rule "git"}} for fetches, remote-tracking comparisons, signed commits, staging, and pushes. Follow {{.Skill "verification-before-completion"}} before claiming a change works or attaching proof. Apply {{.Rule "writing"}} to every title, body, and final message. Use {{.Skill "split-to-prs"}} for any multi-PR split or stack decision.

If the user asked to merge, land, or ship, stop and follow {{.Skill "babysit"}}.


## Step 1: Check Existing PR State

Run:

```bash
gh pr view --json body,title,url,state,mergedAt,number
```

You are working from the current branch. Choose exactly one path for that branch:

- If no existing PR is associated with the branch, prepare a new PR for the branch.
- If `state` is `MERGED` or `mergedAt` is non-empty, follow the merged PR guidance below.
- If an existing PR is associated with the branch and it is open, stop before drafting or editing unless the user clearly asked to update that existing PR.
- If the user clearly asked to update, reword, tighten, revise, or improve the open PR, preserve useful existing title/body content and update only what the user asked to change.
- Before modifying an open PR, read the full existing title and body and save them to a backup file in a temporary directory.
- If the branch has an open PR and the user did not clearly ask to update it, ask whether they want to update the existing open PR or create a new PR for the current branch.

### Merged PRs

When working autonomously, treat merged PRs as historical context and do not edit them.

If the operator requests an edit or the task context explicitly authorizes one, update the merged PR within that scope. When authorization is unclear, ask the operator before editing.

If the operator requests a new PR for a branch with a previously merged PR, continue creating the new PR.

### Split or stack context

YOU MUST USE {{.Skill "gh-stack"}} whenever pull requests branch off one another or depend on an unmerged branch. Do not decide the disposition of an existing pull request inside this skill. Follow **Reuse before recreate** in {{.Skill "split-to-prs"}}, then return here after the split plan identifies the branch this pull request should describe.

## Step 2: Read The Branch

Find the target branch from the workspace or repository context. Follow {{.Rule "git"}} and use its remote-tracking ref, such as `origin/main`.

Run:

```bash
git fetch origin
git log origin/main..HEAD --oneline
git diff origin/main...HEAD
```

If the target branch is not `origin/main`, substitute the correct remote-tracking ref everywhere.

Find the ticket number from the branch name first, then commit messages. Branches usually look like `username/TICKET-12345/descriptive-name`, but ticket prefixes vary by team. If no ticket is available, surface that to the user and keep drafting the body.

Classify the change as one of:

- New feature
- Bug fix
- Follow-up or maintenance

## Step 3: Read Review Context

Before drafting, read the reviewer-relevant context that is available from the branch, existing PR body, user message, ticket links, Slack links, Glean when available, design docs, dependency PRs, dashboards, and artifacts.

Include supporting references when the change depends on requirements, design decisions, external tools, or API contracts. Read each source, explain its relevant finding in the description, and include a link to the source. Use official documentation for tools and APIs and project specifications or source discussions for project decisions. A ticket link does not replace these references.

Use that context to answer:

- Why is this change needed now?
- What behavior, workflow, data contract, or operational state changes for users, consumers, reviewers, or downstream systems?
- Which linked sources are review inputs versus prep-only sources?

If linked context is unavailable, do not invent motivation. Draft from the branch facts and ask for the missing context when the reason for the change is material to reviewing it.

## Step 4: Draft The Title

Write the title around the problem, request, or workflow reviewers already know. Use terms from the original ticket, incident, discussion, or investigation when they accurately identify the change.

When a ticket exists, put its ID in square brackets before the title. Otherwise, omit both the prefix and the `Ticket:` line. Do not use `[NO TICKET]` or another placeholder. Use backticks only around code symbols.

Start the title itself with an imperative verb. For a bug fix, state what fails and under what conditions. For a new capability, state what the change enables and for whom. Include the affected system or workflow when that helps reviewers recognize the work.

When a larger investigation uncovers a separate problem, identify the specific problem this PR fixes. Explain how the investigation uncovered that problem in `Background`.

Include implementation details in the title when reviewers already understand the work in those terms. Otherwise, explain the implementation in `Changes`.

Reviewers familiar with the issue should recognize the PR from its title alone. Other reviewers should still understand what the PR addresses.

## Step 5: Draft a PR Description

Write for a lightly technical reviewer who may lack prior context. Apply {{.Rule "writing"}} to every title and description.

Every PR, including a small fix, needs a `### Problem` or `### New feature` heading followed by `### Changes`. Keep each section to one or two short, plain sentences and pair them with a scannable visual (table, list, Mermaid diagram, snippet, or recording) rather than dense prose.

1. Under `Problem` or `New feature`, open with an existing problem or unmet need. Explain its cause and any consequence that helps reviewers understand why it matters. Use evidence from Step 3 and never invent motivation.
2. Under `Changes`, prefer “This PR” or a similar opening that clearly introduces what this change adds, removes, or modifies. Use “This change,” “This fix,” or “This update” when one reads more naturally. When a direct explanation is clearer, begin with an actor or a condition that triggers a specific action.

Explain what people or systems can do afterward, what happens automatically, and when each change takes effect. Avoid “Users now,” repetitive openings, vague references to a PR as “it,” and claims that imply deployment has already occurred. When a setting controls behavior, verify its name and value in source code and explain who can set it and what happens when they do.

### Give reviewers enough context

If a larger investigation, incident, or project uncovered a separate issue, add `### Background` before `Problem` or `New feature` when that context helps reviewers. Explain what prompted that work, what someone observed, and how that finding led to this PR. Link to relevant evidence without suggesting that this PR resolves a broader issue.

Read each opening sentence under `Problem` or `New feature` on its own. It must identify a problem or unmet need even when `Background` comes first. Save openings such as “This PR adds” for `Changes`.

Follow Apple Human Interface Guidelines for clear, accessible language. Use familiar terms and active verbs, keep related ideas together, and cut repetition. Avoid starting sentences with a definite article followed by a component or artifact name. Check every use of "the" and assume a reviewer does not know which item follows it. Introduce an unfamiliar subject with its full name, role, or "a" on first mention before using "the" to refer back to it. Rewrite whole sentences to preserve natural grammar.

Whenever a PR depends on a specialized kernel, protocol, infrastructure, or domain concept, explain it in plain English before relying on it: define what the term is, state the underlying constraint or conflict, and connect it directly to the affected system. Do not list file paths, line counts, function names, commit hashes, or raw tokens in a PR description; reviewers already have the diff for those details.

Explain system behavior and leave line-by-line implementation details in code review. When a tradeoff matters, explain which requirement led to it and how it affects users or operators. Include relevant decisions about retiring a system, changing an authoritative data source, or adopting a new API contract. Add `Impact` or `Demo` only when it contributes distinct information.

### Separate instructions from behavior

When someone must take action, monitor a deployment, coordinate PRs, or wait for a specific condition, add a separate section after `Changes`. Choose a heading that fits, such as `### Rollout instructions`, `### Post-merge instructions`, `### Deployment instructions`, `### Installation instructions`, or `### Merge order`. Omit this section when a change requires neither action nor supervision.

Distinguish possible consequences from observed failures. Explain what merging triggers automatically, who must act next, and how to tell when it is safe to proceed. Explain any risk of acting too early before giving instructions. Verify dependencies against actual workflow behavior and link directly to dashboards, deployment jobs, dependent PRs, and feature flags.

When several feature flags control a rollout, use a table to show activation order, exact flag identifiers, links to their settings, and what each flag enables. Give each destination distinct link text.

### Report completed verification

Include `### Testing` or `### Validation` only for meaningful checks someone completed. Use past tense to explain who performed each check, where it ran, what they did, and what they observed. Use first person for personal observations or identify a specific actor, such as QA or a CI job. Keep outstanding requests under a separate heading such as `### Reviewer checks`.

Before creating or updating a PR with user-visible, CLI, TUI, GUI, or integration changes, exercise the real built application against real services (including real MCP servers, real model turns, and real instances when the change affects them). Compare the base or installed build against the PR build on identical inputs whenever the PR fixes a defect or changes existing behavior.

Link directly to supporting CI jobs, environments, recordings, or artifacts when available. Include a baseline, units, and relevant test conditions for measurements. Distinguish observed results from expectations, and label illustrative data or mockups.

Relevant evidence can include live sessions of the real application, command output, simulator results, deployed checks, smoke tests, screenshots, or recordings. Unit tests alone, linting, formatting, static checks, source searches, mock fixtures, replay harnesses, and standalone test clients do not qualify as live proof. Never record a unit-test runner or a custom test client in place of running the real interface. If a technical constraint prevents live capture, still test the real application directly, state the exact blocker, and label any fallback capture honestly. Ask before including a check if its relevance remains unclear. Mention missing verification only when it materially affects review risk.

### Link supporting evidence

Use inline links beside claims they support. Group other review sources in a compact `### References` section at either end of a description. Link each source once and explain any requirement, decision, or contract reviewers need to evaluate.

Use descriptive labels such as `Design`, `Source`, `Reference`, `Stacked on`, `Depends on`, `Dashboard`, `Artifact`, or `Related` when a link’s purpose would otherwise be unclear. Omit sources used only for preparation. Use plain link text and reserve backticks for unlinked symbols, filenames, endpoints, metrics, and other code identifiers.

### Choose supporting details

Choose a visual when it helps reviewers answer a specific question and place it beside a sentence that explains what to look for. Introduce each visual with a natural sentence ending in a colon. Avoid extra headings or bold captions when surrounding prose already provides context.

- Use Mermaid for dependencies, decisions, or sequences of operations.
- Use before-and-after tables for changes in behavior, configuration, or measurements. Keep inputs consistent across comparisons, and put concrete material values, outputs, commands, or measurements in cells rather than prose sentences unless prose itself is the subject of the change.
- Show representative payloads, configuration diffs, or terminal output when reviewers need to inspect exact values.
- Attach both before-and-after screenshots and recordings by default for every user-visible, CLI, TUI, or UI change. Do not replace real captures with prose-only tables, custom HTML report pages, or a single format. Follow Step 7 for attachments and include relevant behavior, environment, and descriptive alt text.
- Record terminal, CLI, and TUI changes by running the real built binary in a plain, unadorned terminal without decorative frames or overlays (for example, using VHS with `env -u NO_COLOR`, omitting `WindowBar`, and setting `Padding`, `Margin`, and `BorderRadius` to `0`, or recording a real terminal window).
- Capture GUI, desktop, and browser changes with real window screenshots and screen recordings of the running application.
- Prefer placing before-and-after demos in side-by-side tables with screenshots first and recordings below them. Trim every recording to the exact behavior reviewers need to inspect, cutting startup, setup, and idle waits.

Keep the surrounding PR description concise and scannable so reviewers can grasp the problem and change in one pass. Present independent effects in a short list. Keep essential instructions, primary before-and-after screenshots, primary recordings, and core verification results visible inline. Use `<details>` only for secondary edge cases after the primary proof appears inline. Never hide the main feature demo or every screenshot and recording inside `<details>`. Omit visuals that repeat nearby prose, duplicate another visual, or list files and symbols reviewers can inspect in a diff.

## Examples

REQUIRED: Read [references/examples.md](references/examples.md) and [references/style-examples.md](references/style-examples.md) in full before drafting any pull request and match their short sections and visuals.

## Step 6: Show Draft For Approval (When Requested)

If the operator asks to review or approve the PR before publication, show the complete title and description in a single Markdown blockquote (`>`) and wait for approval. Preserve headings, links, tables, lists, and other formatting. Do not wrap the blockquote in a code fence or replace the description with a summary.

If the operator did not request pre-publication approval, proceed directly to Step 7.

Keep command logs and branch analysis out of the message. If a blocker prevents publication, explain it in one sentence after the draft.

## Step 7: Write To GitHub

Create pull requests as ready for review. Use `--draft` only when the operator explicitly requests a draft pull request.

Save the proposed description to a temporary Markdown file and pass it to GitHub CLI with `--body-file`. For a title-only edit, omit the body argument to preserve the existing description.

```bash
gh pr create --title '<title>' --body-file path/to/pr-body.md
gh pr edit --title '<title>' --body-file path/to/pr-body.md
gh pr edit --title '<title>'
gh pr edit --body-file path/to/pr-body.md
```

Immediately after creating a pull request, post its URL in a user-visible message before continuing with other work. Include the full PR URL beside every mention of that PR in chat.

If an upload fails, follow the attachment recovery instructions below. Report other creation or update errors and stop.

### Attach photo and video proof

GitHub CLI uploads local images and videos with `--attach`. The repository requires push access for uploads. Other file types are not supported by this flag.

1. Select media that demonstrates the reviewed behavior by capturing paired before-and-after screenshots and recordings from the real application (for example, using plain VHS or a real terminal window for CLI and TUI changes). Trim each video to the exact interaction under review, put screenshots before recordings, and prefer side-by-side tables inline outside `<details>`.
2. Write the PR body or comment to a Markdown file. Reference each local image with meaningful alt text. Put each video reference alone in its paragraph:

   ```markdown
   Users retain their profile edits after a failed save.

   ![Profile edits remain visible beside a save error](./proof.png)

   In this recording, a user retries successfully without reentering any values.

   ![](./proof.mp4)
   ```

3. Upload the referenced files with the command for the authorized PR action:

   ```bash
   gh pr create --title '<title>' --body-file ./pr-body.md --attach ./proof.png --attach ./proof.mp4
   gh pr edit <pr-number> --body-file ./pr-body.md --attach ./proof.png --attach ./proof.mp4
   gh pr comment <pr-number> --body-file ./proof-comment.md --attach ./proof.png --attach ./proof.mp4
   ```

   GitHub CLI replaces matching local references with uploaded URLs. It preserves image alt text from the Markdown. A video reference alone in a paragraph renders as a player; a reference within a sentence renders as a link.

   Repeat `--attach` for multiple files. Attach each file only once per command. Files without matching body references are appended in flag order.

   To append a photo without replacing an existing PR body, run:

   ```bash
   gh pr edit <pr-number> --attach './proof.png#Profile edits remain visible beside a save error'
   ```

   The `#` suffix supplies image alt text for appended files. Without it, GitHub CLI uses the filename. Videos do not support alt text; describe the demonstrated behavior in adjacent prose.

4. Read the saved PR body or comment to find each uploaded video URL. If GitHub appended a URL, place it beside the behavior it demonstrates or in the intended comparison cell. Remove duplicate references without uploading the video again. When replacing an outdated recording, keep any original recording that still demonstrates the previous behavior.
5. Inspect the rendered PR or comment on GitHub. Confirm that each attachment appears once in its intended location, images display, videos play, and local paths no longer appear.

If an upload fails, inspect the saved content before retrying. GitHub may have accepted some files before the command failed. Retry only missing attachments.

## Step 8: Verify The Published PR

After creating or updating a PR, read its published title, description, and full diff on GitHub.

```bash
gh pr view --json title,body,url,state,files,headRefOid
gh pr diff
```

Check each claim in the PR description against the changes reviewers can inspect in this PR. Exclude local reports, temporary files, and work from other PRs unless this PR includes them.

## Step 9: Return The Final Output

Include the full PR URL beside every mention of the PR.

- If the complete PR title and description have not been shown in chat yet, output the published title and body from `gh pr view` in a single Markdown blockquote (`>`), followed by a blank line and the PR URL.
- If the draft blockquote was already shown in chat during Step 6, output the PR URL.

Do not wrap the blockquote in a code fence or add operational preamble or status narration.
