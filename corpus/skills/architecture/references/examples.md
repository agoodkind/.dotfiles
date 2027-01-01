# Architecture Examples

## Declarative configurations

### Workflow event branching

#### Bad

One `.github/workflows/deploy.yml` workflow triggers on `schedule`, `workflow_dispatch`, and tag pushes, gating staging and production jobs with `if: ${{ github.event_name == 'schedule' || startsWith(github.ref, 'refs/tags/v') }}` and step-level `if:` checks. A shared `.github/actions/build/action.yml` composite action gates macOS and Linux steps with `if: inputs.cgo == 'true'` and `if: runner.os == 'Linux'`.

#### Good

Separate `.github/workflows/nightly-staging.yml` (`on: schedule`) and `.github/workflows/tag-production.yml` (`on: push: tags: ['v*']`) workflows each call one shared reusable `_deploy.yml` workflow with explicit inputs and without `if:` branches. Separate `.github/actions/compile-go/action.yml` and `.github/actions/compile-cgo/action.yml` composite actions run unconditional steps for each build mode without `if:` checks.

### Inline shell blocks and custom wrapper scripts

#### Bad

A CI workflow embeds a 40-line `run: |` block that calls `curl` to post a deployment status, installs CLI packages with `apt-get` at job start, and runs a custom `upload.py` script to archive and cache build outputs.

#### Good

The workflow uses maintained declarative actions (`actions/cache`, `actions/upload-artifact`, `octokit/request-action`), installs CLI tools inside the builder `Dockerfile`, and declares the build command in `compose.ci.yaml`.

### Loops, repeated callers, and hardcoded lists

#### Bad

A workflow runs a bash `for` loop over `us-east`, `eu-west`, and `ap-south` to validate Helm charts, repeats six separate reusable-workflow calls for six small library packages, or hardcodes a directory list (`pytest tests/auth tests/cart tests/search`) in a runner configuration.

#### Good

The workflow uses `strategy.matrix` over regions or library packages calling one shared validation action, and test runners use native selectors such as `pytest -m smoke` or `go test -tags smoke ./...`.

## Hexagonal systems design

### Core isolation and per-technology adapters

#### Bad

A `pricing/` core package imports SQL drivers, Redis clients, and system `time.Now()` directly inside discount and cancellation rules, forcing every caller and unit test to inherit database drivers and external I/O.

#### Good

A pure `pricing/` core module defines domain types, port interfaces (`RateStore`, `Clock`, `ExchangeRateFeed`), and in-memory pricing rules, while separate `adapters/postgres`, `adapters/redis`, and `adapters/fxhttp` modules depend inward on `pricing/` only.

### Generic boundary hygiene

#### Bad

A shared `checkout/dispatcher.go` boundary file translates Stripe currency rounding and PayPal webhook status codes inline before calling the payment interface.

#### Good

The `checkout/dispatcher.go` boundary passes typed `ChargeRequest` values without vendor branching, and `adapters/stripe` and `adapters/paypal` handle provider-specific rounding and status translation.

### Infrastructure ports and workspace boundaries

#### Bad

One environment workspace installs a log-forwarding agent inline while an application workspace (`catalog-api`) embeds object-storage credentials directly, or sibling `payments` and `shipping` infrastructure workspaces import each other's state to share a naming convention.

#### Good

Each cluster workspace instantiates a reusable `modules/observability/log-sink` module that exposes a standard log-destination contract so application workloads declare only a log stream name without storage credentials, and each workspace imports a standalone `modules/naming` leaf module independently.
