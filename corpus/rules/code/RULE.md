
## Errors

Let a missing required input, file, or dependency fail loudly with a clear, concise, and direct action. Do not hide failures with a default or fallback.

## Subagents

Give each subagent a detailed, narrow prompt with concrete paths, the exact question or change, and the shape of the answer you need. DO NOT NARRATE THE USER's CONVERSATION. DO NOT MENTION ANYTHING UNRELATED TO THE DIRECT TASK AT HAND.

## Ruby

Use one guard clause per condition (for example `return unless x`, `return unless y`, `return if z`).

## Cross-language scripts

When code calls out to another language (AppleScript via `osascript`, SQL, shell via `subprocess`, and similar cases), write the script in its own file with the matching extension (`.applescript`, `.sql`, `.sh`). NEVER embed a different language inside another.

Load that file at runtime and substitute dynamic values with the host language's templating primitives.

This keeps each language in its own file where editors, linters, and syntax highlighting work correctly.
