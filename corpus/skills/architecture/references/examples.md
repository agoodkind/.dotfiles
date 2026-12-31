# Architecture Examples

## Declarative configurations

### Workflow event branching

#### Bad

One `release.yml` workflow triggers on both `push` and `pull_request` and gates jobs with `if: ${{ github.event_name == 'pull_request' && github.event.label.name == 'preview' || needs.prepare.result == 'success' }}`.

#### Good

Separate `release.yml` (`on: push`) and `pr-preview.yml` (`on: pull_request: types: [labeled]`) workflows each call one shared reusable workflow without `if:` branches.

### Inline shell blocks and custom API scripts

#### Bad

Workflow files contain large `run: |` shell blocks or custom `sync.mjs` and `package.rb` scripts that wrap REST calls with `curl`, probe runner CPU counts in bash, or install build tools imperatively at job start.

#### Good

Workflows use declarative actions (`octokit/request-action`, `actions/cache`), native tool flags (`cargo --jobs default`), tooling installed in the build `Dockerfile`, and build commands declared in `compose.release.yaml`.

### Loops, repeated callers, and hardcoded lists

#### Bad

A workflow runs a shell `for` loop to sign artifacts across `amd64` and `arm64`, invokes a multi-job reusable workflow separately for each library package, or hardcodes a package list (`go test ./pkg/a ./pkg/b`) in Compose.

#### Good

A workflow uses `strategy.matrix` over target architectures or library modules calling one shared check action, and Compose uses native selectors such as `go test -tags integration ./...`.

## Hexagonal systems design

### Core isolation and per-technology adapters

#### Bad

A `core/` module mixes database drivers, message-broker clients, or CGO bindings alongside domain types and services, or couples cache-freshness rules directly to system clocks, disk I/O, and HTTP clients.

#### Good

A pure `core/` module contains domain types, port interfaces (`OrderReader`, `OrderRepository`), and in-memory decision logic, while separate `adapters/postgres`, `adapters/sqs`, and `adapters/http` modules depend inward on `core/` only.

### Generic boundary hygiene

#### Bad

A shared `internal/runtime/sessions.go` boundary file performs `ProviderAlpha` and `ProviderBeta` parameter normalization while wiring RPC calls.

#### Good

The `internal/runtime/sessions.go` boundary passes typed launch intent without interpreting provider policy, and `adapters/provider_alpha` and `adapters/provider_beta` perform provider-specific normalization.

### Infrastructure ports and workspace boundaries

#### Bad

One cluster workspace installs a certificate controller inline while a tenant workload workspace (`billing-api`) stores DNS provider tokens, or sibling infrastructure workspaces import one another to share a naming prefix.

#### Good

Each cluster's wiring file instantiates a reusable `modules/kubernetes/tls-issuer` module that exposes a standard `ClusterIssuer` port so workloads declare only a `Certificate`, and each workspace imports a dedicated leaf module independently for shared prefixes.
