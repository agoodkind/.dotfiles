
# Architecture

REQUIRED: Read {{.SkillFile "architecture" "references/examples.md"}} in full before designing or modifying workflows, infrastructure configurations, or module boundaries.

## Declarative configurations

Express desired state, triggers, targets, and composition in configuration files instead of imperative scripts or conditional branches.

- Do not write `if:` conditionals or shell `if` / `||` branches in `.yml` or `.yaml` files under `.github/` (including workflows, reusable workflows, and composite actions). Decompose distinct triggers, platforms, or modes into separate workflow files or separate composite actions instead.
- Replace inline `run: |` shell blocks, custom wrapper scripts, and manual API calls with existing declarative actions (such as `octokit/request-action`, `actions/cache`, or shared repository actions) and native tool flags.
- Use native `strategy.matrix` definitions instead of shell `for` loops or repeated per-module workflow callers.
- Use native selectors such as build tags or test markers instead of hardcoded package or directory lists that drift as code changes.
- Declare build environments, runtime tooling, and command invocations in `Dockerfile`, `compose.*.yaml`, and infrastructure wiring files instead of imperative provisioning steps or conditional template logic.
- Keep shared configuration values in one source of truth rather than duplicating literals across workflows, Makefiles, and templates.

## Hexagonal systems design

Isolate domain logic behind explicit ports and place every external technology in a dedicated adapter that depends inward.

- Keep core modules (`domain`, `service`, and pure decision logic) free of database, broker, transport, filesystem, clock, network, and CGO dependencies so core logic runs and tests in memory.
- Split adapters by technology (for example `adapters/postgres`, `adapters/redis`, `adapters/sqs`, `adapters/grpc`) so consumers import only the adapters they use and do not inherit unrelated transitive dependencies.
- Keep adapter-specific translation and vendor policy inside adapter packages. Generic boundary files pass typed, uninterpreted intent without provider-specific branching.
- Wire concrete adapters to ports only in executable entrypoints (`server`, `cli`, workers, or workspace wiring files).
- Apply the same port-and-adapter boundary to infrastructure modules: expose a reusable module that owns the provider contract so tenant workloads declare only the abstract resource without provider credentials or implementation details.
- Extract shared contracts or naming conventions into a dedicated leaf module instead of letting sibling workspaces import each other.
