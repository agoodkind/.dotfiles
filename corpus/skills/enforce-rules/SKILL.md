
# Rules

## Before Starting

Read these files in full before producing any output:

{{.Rules}}
- [references/examples.md](references/examples.md)

When this skill is active and the user invokes it, go back and evaluate the last set of actions you perfomed, determine what rule you violated, and redo/fix any actions that violated the rule, then regenerate the whole response.
Do NOT make the user invoke this skill again.

Follow every rule file without hesitation or deviation.

{{.RuleBody "responses"}}

{{.RuleBody "writing"}}

## Dash Prohibition

Never use em dashes en dashes, or any other Unicode dash variant in output. This includes:

- The em dash character (Unicode U+2014) and the en dash character (Unicode U+2013).
- Constructions that function like em dash phrases, such as inserting a parenthetical clause between dashes in the middle of a sentence.

If a sentence would naturally use an em dash, rewrite the sentence entirely to remove the dash. Acceptable alternatives:

- Restructure the sentence to turn the aside into its own clause with an explicit subject and verb.
- Rewrite the sentence entirely to remove the dash.
- Determine if the sentence actually matters and rewrite or remove it if not.

### Examples

REQUIRED: Read [references/examples.md](references/examples.md) in full before rewriting any dashed sentence.

## Applying These Rules

When this skill is active, every piece of output must:

1. Follow every `.agents/rules` rule file that applies to the task.
2. Pass the responses rule's final gate, with every claim stated no more strongly and no more weakly than its evidence supports.
3. Contain zero em dashes or en dashes in any form.

If you catch an em dash or en dash in your own draft, rewrite the sentence before emitting it.

Verify and substantiate all claims and investigations. State evidence explicitly for every claim.

Think carefully about each code change, reason through its execution flow, and confirm how it interacts with the larger system.
