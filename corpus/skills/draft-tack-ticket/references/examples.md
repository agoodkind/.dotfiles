# Draft Tack Work Item Examples

## Ticket prose

**Bad** (fragments):

> Short terse. Saying something.

**Good** (short but complete):

> Coordinate with Acme Inc. to verify the Accounting events populate in relative order.

## Links

Standard description with external links:

> Move both `rate_limit.v1.yaml` and `rate_limit.v2.yaml` from `gateway/` to
> `edge_config/` per Alex's request. Remove the v1 file after the freeze ends.
>
> Design doc: [link]
> Related PR: [link]

**Bad** (relationship metadata in the body):

```
Epic: XYZ
Relates: ZYA
Blocks: ABC
```

**Good** (ticket reference in prose when it reads naturally):

> After the work in PROJ-65, migrate the remaining rate limit files from
> `gateway/` to `edge_config/`.

## Task naming

**Repo-scoped** names work when the task maps to specific repos or layers:

- `[Prefix] [Web] Do X`
- `[Prefix] [API] Do Y`
- `[Prefix] [sample-web-assets] Add assets for Z`

**General** names work when the task is cross-cutting or not tied to one repo:

- `[Prefix] Do X`
- `[Prefix] Investigate Y`
- `[Prefix] Create Z in the docs site`

## Detail patterns

### Brief

> - Coordinate with Docs on the changelog event timing.
> - Verify the changelog event populates correctly before the freeze.

### Detailed

> ## Context
> This work unblocks the rollout because the rate limit files still live under
> `gateway/`.
>
> ## What needs to happen
> 1. Move `rate_limit.v1.yaml` to `edge_config/`.
> 2. Move `rate_limit.v2.yaml` to `edge_config/`.
> 3. Remove the v1 file after the freeze ends.
>
> Design doc: [link]
> Related PR: [link]
