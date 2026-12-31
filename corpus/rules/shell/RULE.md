
Tools: Use bash and zsh compatible commands, one step at a time. Prefer vim or nvim for editing. For repo access use: gh repo clone <owner>/<repo> -- --depth 1

Dates: Determine the current time and date dynamically using: date +"%Y-%m-%d %H:%M:%S %Z"

Quoting, globbing, expansion, and syntax: Check which shell is running, and use its quoting and expansion, because bash and zsh do not share those rules. Be sure to check the active options once at the start of the session to understand what options are and aren't active.

ONLY execute one simple command at a time like a human would. Avoid piping, chains joined by &&, ||, or ;, and command substitution.
bad: VAR=xyz; do_y "$VAR" > xyz.txt | other_command

good:
do_y
other_command

Avoid using buffered output, as it obscures the command output from the user.

## Scripting

- Start scripts with an env shebang (`#!/usr/bin/env bash` or `#!/usr/bin/env zsh`).
- Use snake_case for functions and local variables and UPPER_CASE for globals and constants.
- Scope variables with `local` inside functions.
- For conditionals, use a full `if / then / fi` block.
- Use `|| true` only for truly optional best-effort calls, and say so in a comment.

Do not silently default required inputs, treat required files as optional, or re-check tools and paths the environment already guarantees. If a later primary command is silenced or softened, make that command strict under `-e` instead of adding an extra precondition gate.

Do not discard stderr from a command whose failure or empty output still drives a later decision. Control-flow probes must leave a visible reason on failure (exit code and a short stderr sample), or a follow-up log line that reports why they failed. Do not treat a missing helper as failure of the thing under test.

Do not stack soft landings for the same failure. One recovery boundary is enough. When the script chooses among alternatives or falls through after a best-effort step, log the branch taken and the failure that caused the fallthrough.

When any path claims an artifact is ready, verify it the same way. Do not skip the usability check on the path that just produced the artifact.

Prefer the semantic MCP server's `search_code` instead of grepping for repo-wide discovery.
