<!-- Source: https://github.com/github/gh-stack/blob/v0.3.0/skills/gh-stack/references/stack-design.md -->

# Designing a stack

Read this guide before running `gh stack init` to decide what belongs in each layer.

## Contents

- [Plan the layers before writing code](#plan-the-layers-before-writing-code)
- [Branch naming](#branch-naming)
- [Staging changes deliberately](#staging-changes-deliberately)
- [When to add a layer](#when-to-add-a-layer)
- [One stack, one story](#one-stack-one-story)

## Plan the layers before writing code

A stack is a dependency chain. When code in one layer depends on code in another, place that dependency in the same branch or a lower branch. Planning layers up front costs less than restructuring later because `gh stack` does not provide a non-interactive in-place reorder. Fixing layer order requires running `unstack` and `init` again.

Decide the layers first, then write code into each branch:

```text
(main) <- todo-app/models <- todo-app/api <- todo-app/frontend <- todo-app/integration
```

Example layer responsibilities:

- `todo-app/models` defines shared types and schema.
- `todo-app/api` adds routes that call the models.
- `todo-app/frontend` adds components that call the routes.
- `todo-app/integration` adds tests that exercise the whole feature.

This example illustrates structure only. Derive the stack topic and layer names from the actual task instead of reusing `todo-app` or these example branch names.

Do not implement everything on one branch and split the work afterward. When a task warrants a stack, create the stack before editing files.

## Branch naming

Prefer a shared topic prefix with the layer's concern in `<topic>/<concern>` form, such as `billing/schema`, `billing/api`, or `billing/ui`. That convention keeps related branches recognizable without generic branch labels that collide across stacks. User and repository branch naming conventions take precedence over this default.

`gh stack` uses branch names verbatim without prepending prefixes or transforming slashes. For example, `gh stack add refactor/foo` creates a branch literally named `refactor/foo`.

When a command passes `-m` without a branch name, `gh stack` generates a date-and-slug name from the commit message, such as `03-24-add_api_routes`. Provide an explicit branch name instead.

## Staging changes deliberately

Use `git add` and `git commit` directly instead of the `add -Am` shortcut to control which files belong in each branch. With multiple modified files in the working tree, stage and commit the subset for the current layer first. Create the next branch afterward and stage the remaining files there:

```bash
git add internal/models/user.go internal/models/session.go
git commit -m "Add user and session models"

gh stack add api-routes
git add internal/api/routes.go internal/api/handlers.go
git commit -m "Add user API routes"
```

A branch may contain multiple commits when every commit serves the same concern. Place a change for a different concern in a separate branch.

Without `-Am`, `gh stack add <branch>` does not modify the working tree. Any uncommitted changes remain in the working tree on the new branch. Commit or stash before adding a branch when the new layer needs a clean working tree.

## When to add a layer

Add a branch when starting a different concern that depends on earlier layers in the stack.

Signals that warrant a new layer:

- The next changes shift from backend to frontend, or from core logic to tests or documentation.
- The next changes require a different reviewer audience.
- The current branch's diff is already large enough to review on its own.

A layer that requires more than one sentence to summarize usually belongs in two layers.

## One stack, one story

A stack should read as a coherent progression from bottom to top while reviewers inspect each pull request in order.

Use a single stack when every branch serves the same feature or project, even across different concerns.

Start a separate stack for unrelated work, such as a different feature, an unrelated bug fix, or an independent refactor. Do not combine separate efforts in one stack. Run `gh stack init` to start a new stack, or run `gh stack checkout <target>` to switch between existing stacks.

A trivial incidental fix can remain in the current stack. Move that work into its own stack if it grows into a separate effort.
