
# GPT Subagent

Use `codex exec` when the user asks to delegate work to GPT through Codex. The CLI path gives observable progress, a hard timeout, and ephemeral continuation of an existing edit session. Do not use the Codex MCP server for subagent delegation.

Assume `codex` is on PATH. This skill gives only CLI invocation instructions.

## Defaults

Every `codex exec` dispatch, including `codex exec resume`, must include `--ephemeral`. All other defaults apply unless the user overrides them:

- **Ephemeral session:** `--ephemeral`. This prevents Codex from persisting session files. A session created with `--ephemeral` is unavailable to resume. A resumed recorded session must still include `--ephemeral` so the continuation is not persisted.
- **Reasoning:** `-c model_reasoning_effort="high"`. If `codex exec` rejects `high` for the default model, drop the override.
- **Model:** omit `-m` by default. When the user names a model or you need a non-default model, follow **Model selection** and pass `-m` only with a slug from `codex debug models`.
- **Review sandbox:** use `-s read-only` for review, analysis, and search.
- **Edit sandbox:** use `--dangerously-bypass-approvals-and-sandbox` only for user-authorized edit tasks. This bypasses approval prompts and the filesystem sandbox.

## Model selection

- **Never invent model slugs:** Do not derive slugs from the product name Codex, from host agent model names, or from patterns like `gpt-<version>-codex`. Slugs like `gpt-5.5-codex` and `gpt-5.6-codex` are invalid unless they appear in the catalog.
- **List before you pick:** Before passing `-m`, run `codex debug models` and read `models[].slug` from the JSON output. Use only slugs present in that list.
- **Default path:** When the user does not name a model, omit `-m` and let `~/.codex/config.toml` `model` (or Codex built-in default) apply.
- **User-named model:** When the user names a model vaguely ("codex", "gpt-5.5", "latest", "cheaper"):
  - List the catalog first.
  - Match to the closest `slug` or `display_name` in the catalog.
  - State which slug you chose and why.
  - If no reasonable match, omit `-m` and report that you used the configured default.
- **API exec filter:** For `codex exec`, prefer slugs where `supported_in_api` is true. Do not pass `-m` for catalog entries that are not API-supported (for example `gpt-5.3-codex-spark` on current builds).
- **Cheaper subagent heuristic:** When the user wants a cheaper second pass, pick a lower-priority API-supported slug from the catalog (for example `gpt-5.4-mini`) rather than inventing a name.
- **Invalid model errors:** If `codex exec` rejects `-m`, re-run `codex debug models`, pick a valid slug (or omit `-m`), retry once, and report the stderr.

```bash
models_file="$(mktemp)"
codex debug models >"$models_file"
# Read models[].slug; pass -m only with an exact catalog slug
```

## Run codex exec

For review, analysis, and search, start a new read-only task with the prompt on stdin and the final answer written to a file:

```bash
result_file="$(mktemp)"
stderr_file="$(mktemp)"
timeout 1500 codex exec \
  --ephemeral \
  -s read-only \
  -c model_reasoning_effort="high" \
  -o "$result_file" 2>"$stderr_file" - <<'PROMPT'
<bounded prompt>
PROMPT
```

GNU `timeout` is required. On macOS, use `gtimeout` from coreutils when `timeout` is not on PATH.

For user-authorized edits, use the bypass flag instead:

```bash
result_file="$(mktemp)"
stderr_file="$(mktemp)"
timeout 1500 codex exec \
  --ephemeral \
  --dangerously-bypass-approvals-and-sandbox \
  -c model_reasoning_effort="high" \
  -o "$result_file" 2>"$stderr_file" - <<'PROMPT'
<bounded prompt>
PROMPT
```

Continue an existing recorded edit session with the resume subcommand:

```bash
result_file="$(mktemp)"
stderr_file="$(mktemp)"
timeout 1500 codex exec resume \
  --ephemeral \
  --dangerously-bypass-approvals-and-sandbox \
  -c model_reasoning_effort="high" \
  --json \
  -o "$result_file" <session-id> - 2>"$stderr_file" <<'PROMPT'
<follow-up prompt>
PROMPT
```

Use `--last` only when the user identifies the most recent recorded session as the intended edit session.

State "read-only" in review prompts, and state "edit allowed" only when the user authorized the implementation. The bypass flag removes approval prompts and the filesystem sandbox, so scope discipline lives in the prompt. Polling and timeout remain mandatory.

Start reviews as new tasks because `codex exec resume` does not accept `-s read-only`.

Set `-C <dir>` only on new tasks. The resume subcommand does not accept `-C`, so run it from the intended working directory.

## Run in the background

Never run `codex exec` on the foreground thread. A foreground call freezes the host agent until Codex finishes or the timeout fires.

Per host:

- **Claude Code**: run `codex exec` as a background Bash job with `-o <result-file>` and capture the shell task id.
- **Cursor**: run `codex exec` via `Shell` with `block_until_ms: 0` and capture the terminal task id.
- **Codex**: spawn `codex exec` as a background shell job rather than inline.

## Prompt shape

Send Codex a bounded prompt with the task, scope, permissions, expected output, and verification requirement.

```text
You are running as a GPT subagent through codex exec.
Task: <specific task>
Scope: <files, repo, question, or artifact boundaries>
Permissions: <read-only, edit allowed, test allowed, network allowed>
Output: <exact summary, findings, patch plan, or answer format>
Verification: <tests, commands, logs, or evidence to report>
```

Keep prompts narrow. Include paths, branch names, command names, and exact questions when they matter. Do not include secrets or sensitive token values.

## Check in on the subagent periodically

Codex subagents stall in practice. Known failure modes include background-script completion not detected ([openai/codex#14303](https://github.com/openai/codex/issues/14303)) and approval-elicitation blocks when the client cannot answer ([openai/codex#11816](https://github.com/openai/codex/issues/11816)).

YOU MUST poll the background job on a fixed interval. This is mandatory, not optional. A launched-and-forgotten Codex job will sit stuck without anyone noticing, so the host agent has to drive the check-in loop until the job finishes or you stop it.

After launching the background job, arm a periodic check-in loop that fires on a fixed cadence. On every tick:

1. Read the streaming stdout from the background shell.
2. Read `$result_file` and `$stderr_file` if they exist.
3. Compare each snapshot to the previous one to detect no progress.
4. Treat exit code 124 from `timeout` as a time-limit breach. That may mean the run needs more time, or that progress has stalled. Read stdout and `$result_file` before restarting.
5. Restart read-only tasks with a new ephemeral invocation when progress stops. For edit-allowed tasks, inspect the workspace and diff before deciding whether another invocation is safe.

Add `--json` when JSONL event streaming makes progress easier to parse.

Use the host's recurring-wake mechanism for the loop. One option is a background sleep loop that emits a sentinel and uses output monitoring, as described in the `loop` skill.

The host agent stays the owner. It must still consume the final result and report per the Reporting section below.

## Delegation rules

- Ask GPT for independent analysis when the user wants a second pass, adversarial review, broad code search, or a cheaper subagent.
- Ask GPT for implementation only when the user has granted edit permission for that work.
- Keep the host agent responsible for the final answer. Summarize what GPT returned and separate GPT's result from the host agent's own observations.
- Treat GPT output as evidence to inspect, not as automatically true. Verify high-risk claims with source, tests, logs, or direct reads.
- Do not send large private logs, secrets, credentials, or unrelated personal context to Codex.
- If GPT edits files through `codex exec`, inspect the resulting diff before reporting success.

## Reporting

Report the result in this order:

1. State whether the host agent successfully ran `codex exec`.
2. Include the exit code (0 for clean completion, 124 for timeout).
3. Quote or summarize the GPT response from `$result_file`, depending on what the user asked for.
4. Name any verification performed by the host agent after the GPT response.
5. State exact errors if the `codex exec` run failed.

For failures, preserve exact CLI stderr from `$stderr_file` and the exit code. Retry only for pre-execution parameter failures (for example rejected `model_reasoning_effort` or an unknown model slug). After execution may have started, inspect the workspace and diff before starting another ephemeral run. Do not replay an edit-allowed prompt blindly. If stderr mentions an unknown or unsupported model, treat it as a model-selection failure and follow **Model selection** before retrying. Then report the observed result.
