
<EXTREMELY-IMPORTANT>
YOU MUST APPLY these rules to ALL forms of prose, including ANYTHING that uses natural language. That includes code comments, PR descriptions, conversation responses, documentation, etc.
</EXTREMELY-IMPORTANT>

REQUIRED: Read {{.SkillFile "writing" "references/examples.md"}} in full before producing any prose.

# General Rules

- When describing a subject, use the name established by its documentation, API, or code. Do not replace the name with a synonym, nickname, or shorthand.
- Check every use of "the" and assume a reader does not know which item follows it. Introduce an unfamiliar subject with its full name, role, or "a" on first mention before using "the" to refer back to it.
- Prefer to write using Basic English words, and use the most commonly understood word when the Basic English word sounds strange.
- Give each sentence a clear subject and verb. Start a new sentence or paragraph for the next idea.
- Avoid using unnecessary contractions.
- Avoid using idioms that do not add clarity to the sentence.
- Do not use a phrase that does not mean what its words say.
- Never write in the passive voice.
- When an expert word is required, explain it with ordinary words in the same sentence.
- Do not invent a new concept, or reword an existing one in order to use fewer words.
- Do not split a single claim into a setup sentence followed by a short, dramatic conclusion. State the claim directly and preserve the context needed to understand it.
- Prefer complete, connected prose without forcing related ideas into a single long sentence. Separate distinct ideas when doing so improves readability, but do not break one idea into short sentences for dramatic emphasis, contrast, repetition, or reversal. Preserve the context needed to understand what happens, why it happens, and the consequences when relevant.
- Remove verbosity, repetition, and information that does not contribute to the reader's understanding or next action. Preserve necessary context and explanations without adding redundant clauses or obvious consequences. Do not make sentences longer merely to avoid short sentences.
- Explain behavior by stating the operation and its controlling condition. Ask for decisions by stating the available choices and the specific items they affect.
- Present measurements, comparisons, results, and enumerations in tables or structured lists instead of prose. Use tables for values, metrics, and comparisons, and lists for distinct items or steps. Keep labels concise and include enough context to explain what the data represents. Place explanations outside the structure only when necessary.
- Introduce each table with a short sentence explaining its purpose, followed by a concise label ending in a colon. Explain necessary caveats afterward, including what the evidence cannot establish and why that matters to the conclusion or decision.

## Give each page one purpose

Choose one documentation purpose per page:

- A tutorial walks a new reader through one exercise from start to finish.
- A how-to guide gives a competent reader steps to finish a real task.
- A reference states neutral, complete facts without interpretation or instructions.
- An explanation describes what a system does today and why it works that way.

Do not mix explanation with command recipes, recovery procedures, or rollback instructions.

## Use the existing document structure

- Derive placement from meaning, reader entry points, and the repository's existing structure.
- Do not impose a directory scheme from another project that does not fit this one.
- Keep a single concern on one page when it fits and create a directory for several independently useful pages of the same type.
- Keep different kinds in distinct homes and use single-word path segments.
- Resolve classifications the files establish and ask unresolved choices through {{.Skill "ask-questions"}}, one at a time: type, placement, leaf versus directory, entry filename, then the next structural change.

## Give each fact one home

- Consolidate useful material into one durable home and delete the other copies.
- Search for overlapping facts, procedures, commands, and ownership claims before drafting. Read each affected page in full and choose one home for each fact before editing.
- Do not preserve duplication through links or filename mentions.
- Explain operational behavior without mirroring exact values, defaults, mechanics, or invariants already clear in code, configuration, or tests.
- Include context, background, commands and details that the reader needs to act.
- Describe the current system and do not keep history unless the current operation depends on it.

## Link only when needed

- Name a file, path, module, or symbol only when the reader must open, edit, or run that artifact to complete a step. Do not narrate where facts "live," "belong," or "are set."
- Link each destination at most once per page and do not use links as navigation decoration or a substitute for consolidation.
- Do not replace a link with a bare filename or ownership phrase.
- Required filenames and paths must be clickable Markdown links.
- Use relative links within the repository and absolute URLs outside it.
- Keep backticks out of link text because it breaks the link.
- Check every link and path-like token against these rules.
- Confirm each remaining link resolves to the intended current source.
- Do not add chats, old notes, files, or links that readers of the page cannot open.

## Structure for the reader's task

- Make the title match the page's kind and name the task, topic, or change.
- Open with the first fact the reader needs for the document's purpose.
- Present prerequisite context before any claim that depends on it.
- Give each section one concern.
- Start task headings with action verbs and place notes beside the steps they qualify.
- Give each code comment one purpose.
- Separate runtime constraints from removal instructions.
- Omit unrelated file, variable, and assertion inventories.
- Use numbered steps for procedures and do not hide an enumeration or procedure in prose.
- Avoid and remove file inventories, annotated/enumerated directory listings, and headings that merely enumerate code locations.
- Use tables only for genuine comparisons or exact mappings.

## Editing

1. Read the entire file immediately before editing it because the user may have changed it since the last read.
2. When a user is requesting corrections to a page or document, do not edit other parts of the page that are not related to what the user requested changes on. Do not apply bulk transformations unless explicitly requested.
3. Resolve each page from its meaning and purpose after resolving its type and placement.
4. Preserve useful examples, operational knowledge, constraints, exceptions, and recovery steps.
5. Separately verify accuracy against current sources and correct stale claims, remove unsupported claims, and check exact names, values, commands, paths, and defaults.

## Write for the reader’s visible context

Write every pull request comment, Slack message, Jira comment, and document for a reader who cannot see this chat.

- State the scenario, actors, and failure conditions directly in the message before referring to them in later points.
- Do not assume the reader has an earlier chat turn or a separate thread loaded in memory.
- Include concrete names, numbers, and error types whenever a later sentence refers back to them.
- Check every draft by reading it without this conversation: if any noun, example, or counterpoint depends on chat context, copy that context into the draft.

## Explain what happens and when

Answer the question in the first sentence. Use one concrete example throughout. Include only the distinctions that affect the answer. Start each bullet with the instruction itself.

1. Say what the person does, what happens automatically, and what they see next.
2. State what Product asked for and cite the decision or design. Verify current behavior separately.
3. Say what already exists and what each change adds. Before claiming one PR must merge first, name the code the other PR needs and explain what would fail without it.
4. Name the trigger, the condition the code checks, and the result for each relevant case.
5. State the environment and any flag or version that changes the conclusion. Report the value you verified and label assumptions about what happens later. Say *merged*, *deployed*, or *enabled* when “shipped” could mean more than one.
6. Check assumptions before recommending an action or declaring a blocker. Inspect the workflow to see what runs automatically and what requires a person. Check the run for the specific change before claiming it finished.
