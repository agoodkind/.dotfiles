# Pull Request Description Examples

Use fictional organizations, products, services, repositories, ticket IDs, configuration values, and links in skill examples. Preserve realistic technical relationships while removing identifying details.

All scenarios, measurements, and links below serve as illustrations. For a real PR, use verified facts and replace sample links with accessible review sources.

### Automatic updates and one-time setup

````markdown
Title: Automatically update background servers when idle

### New feature

Our command-line client checks for new fork releases at startup, but its background server checks for official releases. Installing a fork release with `--from-cli` disables automatic updates.

### Changes

This PR lets managed servers check hourly for fork releases and install verified updates automatically. While idle connections do not delay scheduled restarts, a server postpones a restart if a turn is in progress, a conversation has queued prompts, or a request still needs a response.

For each new release, an updater follows these steps:

```mermaid
flowchart TD
    A[Verify a new fork release] --> B{Is any work pending?}
    B -->|Yes| C[Wait five seconds]
    C --> B
    B -->|No| D[Restart server]
    D --> E[Confirm a successful response]
```

### Installation instructions

Initial installation immediately restarts a running background server, even during active sessions.

After installing a compatible client release, wait until all work finishes before running this command once.

```sh
examplectl server update --from-cli
```
````

### Package verification

```markdown
Title: Fix daemon installation from fork releases

### Problem

`examplectl server update --from-cli` rejects fork release `2.4.0+custom.2` because its package metadata reports `2.4.0`, while its signed executable reports `2.4.0+custom.2`.

### Changes

This fix includes fork revisions in package metadata and verifies that package and executable versions match before publication.

During cleanup, our installer recognizes both version formats and skips packages with conflicting fork revisions.

### Testing

On a development machine, I tested installation before and after correcting package metadata. Both attempts used an identical signed executable.

Installation results:

| Package version | Executable version | Result |
| --- | --- | --- |
| `2.4.0` | `2.4.0+custom.2` | Rejected |
| `2.4.0+custom.2` | `2.4.0+custom.2` | Accepted |

After installation, I confirmed that an isolated daemon started successfully with version `2.4.0+custom.2`.
```

### Automatic deployment

````markdown
Title: [ACME-205] Show infrastructure previews and deployment results on pull requests

### New feature

Reviewers cannot preview infrastructure changes before merging a PR or see whether deployment succeeded afterward. Our CI workflow currently submits deployment jobs only after merge and does not report results on pull requests.

### Changes

This PR adds automatic plan previews and deployment summaries to pull requests in `example-org/infrastructure`.

When someone opens or updates a PR targeting `main` from a branch in this repository, CI requests a plan for each affected workspace. Subsequent commits cancel any pending previews and update a single PR comment with fresh results.

After merge, CI waits up to 30 minutes for deployment jobs to finish and posts a summary with links to individual jobs.

CI updates each pull request in two stages:

```mermaid
sequenceDiagram
    participant PR as Pull request
    participant CI as CI workflow
    participant D as Deployment service
    rect rgb(225, 238, 255)
        Note over PR,D: Before merge
        PR->>CI: Open or update PR
        CI->>D: Request plans for affected workspaces
        D-->>CI: Return proposed changes
        CI-->>PR: Update plan preview
    end
    rect rgb(223, 245, 227)
        Note over PR,D: After merge
        PR->>CI: Merge into main
        CI->>D: Submit deployment jobs
        D-->>CI: Return deployment results
        CI-->>PR: Post deployment summary
    end
```

### References

- Ticket: [ACME-205](https://example.com/issues/ACME-205)
- Depends on: [Plan and deployment comments](https://example.com/pull/201)
- Depends on: [Authentication for preview plans](https://example.com/pull/202)
````

### Performance improvements

```markdown
Title: Reduce CI delays caused by timeout tests

### Problem

Pull request checks take nearly two minutes to complete because several tests wait for real timeouts of up to 60 seconds.

### Changes

This PR lets tests advance a simulated clock to exercise timeout behavior without waiting for real time to pass. Production timeout settings remain unchanged.

### Testing

A [CI job](https://example.com/ci/runs/482/jobs/17) ran `go test -count=1 ./...` five times per revision on a single Linux runner with a warm build cache.

Median execution times:

| Scope | Before | After | Reduction |
| --- | ---: | ---: | ---: |
| **Full test suite** | **112.0 s** | **8.4 s** | **92.5%** |
| Request handling | 95.0 s | 4.2 s | 95.6% |
| Retry scheduling | 32.0 s | 2.1 s | 93.4% |
| Connection management | 14.0 s | 1.4 s | 90.0% |

Individual package durations overlap because Go runs package tests concurrently.
```

### User-visible behavior

```markdown
Title: [ACME-241] Fix lost profile edits after failed saves

### Problem

Customers lose their unsaved edits whenever a failed save causes their profile to reload previously saved values.

### Changes

This fix preserves unsaved edits and displays an error beside **Save**, allowing customers to retry without reentering their information.

### Demo

In this example, a customer changes their display name from **Sam** to **Sam Rivera**, but a network outage interrupts their save request.

Profile form after a failed save:

| Field | Before | After |
| --- | --- | --- |
| Display name | Sam | Sam Rivera |
| Error message | Save failed | Save failed |
| Recovery | Reenter changes and retry | Retry immediately |

### References

- Ticket: [ACME-241](https://example.com/issues/ACME-241)
- Recording: [Failed profile save and successful retry](https://example.com/recordings/profile-retry)
```

### Discovery during another investigation

```markdown
Title: Fix missing orders in CSV exports over 100 rows

### Background

While investigating [shipment delays after a warehouse outage](https://example.com/incidents/482), Support exported a list of affected orders to contact customers. Although their dashboard showed 137 affected orders, their CSV contained only 100.

Engineering [reproduced this discrepancy with unrelated searches](https://example.com/discussions/529) and traced it to how CSV exports handle paginated results.

### Problem

CSV exports retrieve only one page of search results. Because each page contains up to 100 orders, larger exports silently omit additional matches.

### Changes

This PR updates CSV exports to retrieve every page of matching orders while preserving filters and sort order.

### Validation

Repeating Support’s original search in a [development environment](https://example.com/environments/orders-dev) after applying this fix produced a [CSV export](https://example.com/artifacts/orders-export.csv) containing all 137 matching orders, each appearing exactly once.

Export results:

| Measure | Before | After |
| --- | ---: | ---: |
| Matching orders | 137 | 137 |
| Exported orders | 100 | 137 |
| Missing orders | 37 | **0** |
```

### API and event contracts

````markdown
Title: [ACME-318] Publish account updates to downstream services

### New feature

Services that rely on account replication will stop receiving customer profile updates when [account replication retires](https://example.com/design/account-replication).

### Changes

This PR publishes an `account.updated` event after each successful profile update. Subscribers can identify which fields changed, compare previous and current values, and determine why each change occurred.

For example, when a customer changes their preferred language from English to Spanish, subscribers receive an event like this one:

```json
{
  "event": "account.updated",
  "account_id": "12345",
  "reason": "customer_preference",
  "changed_fields": ["language"],
  "previous": {
    "language": "en"
  },
  "current": {
    "language": "es"
  }
}
```

### References

- Ticket: [ACME-318](https://example.com/issues/ACME-318)
- Contract: [Account update event schema](https://example.com/schemas/account-updated)
- Depends on: [PR #317: Provision account event infrastructure](https://example.com/pull/317)
````

### Coordinating dependent PRs

````markdown
Title: Add storage for delivery instructions on orders

### Problem

Customers cannot provide delivery instructions at checkout because order records lack a field to store them.

### Changes

This PR adds a nullable `delivery_instructions` column to `orders`, allowing existing orders to remain valid without delivery instructions.

### Merge order

Merging this PR automatically starts a production database migration. Wait for that migration to succeed before merging [PR #42](https://example.com/pull/42), which automatically deploys an updated version of Orders API.

Deploying PR #42 too early could cause order queries to fail because they depend on `delivery_instructions`.

After merging this PR, check [migration status](https://example.com/deployments/orders) and follow these steps:

```mermaid
flowchart TD
    A{Migration status}
    A -->|Running| B[Wait]
    B --> A
    A -->|Failed| C[Resolve migration failure]
    C --> D[Retry migration]
    D --> A
    A -->|Succeeded| E[Merge PR #42]
    E --> F[Deploy Orders API automatically]
```
````

### Coordinating multiple feature flags

```markdown
Title: Let customers add delivery instructions at checkout

### Problem

Customers must contact support after placing an order to provide delivery instructions.

### Changes

This update lets customers add delivery instructions at checkout and makes those instructions available to drivers in their delivery app.

### Rollout instructions

Older API instances can accept orders without saving delivery instructions. After this PR merges, monitor [Orders API deployment progress](https://example.com/dashboards/orders-api) and wait until every production instance runs this release.

To ensure drivers can read delivery instructions before customers begin submitting them, enable these flags in order:

| Order | Feature flag | Production settings | What it enables |
| --- | --- | --- | --- |
| 1 | `ORDER_INSTRUCTIONS_STORAGE` | [Orders API](https://example.com/flags/order-instructions-storage) | Orders API saves and retrieves delivery instructions. |
| 2 | `DRIVER_DELIVERY_INSTRUCTIONS` | [Driver app](https://example.com/flags/driver-delivery-instructions) | Drivers can view instructions for assigned deliveries. |
| 3 | `CHECKOUT_DELIVERY_INSTRUCTIONS` | [Checkout](https://example.com/flags/checkout-delivery-instructions) | Customers can enter delivery instructions at checkout. |
```

### Infrastructure changes and provider references

````markdown
Title: [ACME-420] Show service configuration changes in `infractl plan`

### Problem

Reviewers cannot see proposed service configuration changes in `infractl plan` because deployment scripts apply those settings directly after merge.

### Changes

This PR manages service configuration through provider resources, allowing reviewers to inspect proposed changes during [infrastructure planning](https://example.com/docs/plan/) before approving a deployment.

For example, increasing memory allocation for an application server from 4 GiB to 8 GiB would produce a plan like this:

```diff
  resource "example_service" "application" {
      name      = "application-server"
-     memory_mb = 4096
+     memory_mb = 8192
  }
```

### Impact

Increasing memory allocation requires a service restart under our [deployment policy](https://example.com/design/service-deployment). Reviewers can now identify changes that require a restart and schedule maintenance before deployment.

### References

- Ticket: [ACME-420](https://example.com/issues/ACME-420)
- Provider documentation: [Resource lifecycle](https://example.com/docs/resource-lifecycle/)
````

### Conditional behavior

```markdown
Title: [ACME-310] Prevent unintended changes to PR descriptions during review

### Problem

Asking an agent to review a pull request can cause it to overwrite an existing description because review and editing share a single workflow.

### Changes

This PR separates review from publication and requires explicit authorization before an agent edits a pull request on GitHub.

Agent behavior varies by request:

| Request | Before | After |
| --- | --- | --- |
| “Review this PR.” | May rewrite an existing description during review. | Reports findings in chat. |
| “How would you improve this description?” | May publish suggested improvements directly. | Suggests improvements in chat. |
| “Draft a new description.” | May replace an existing description on GitHub. | Presents a complete draft for approval. |
| “Update this PR’s rollout instructions.” | May rewrite unrelated sections. | Edits only rollout instructions. |
| “Make it better.” | May assume permission to publish. | Asks whether to suggest changes or publish edits. |

### References

- Ticket: [ACME-310](https://example.com/issues/ACME-310)
- Related: [Report of an unintended PR edit](https://example.com/reports/pr-description-edit)
```

### Small follow-up without a ticket

```markdown
Title: Clear stale save warnings after a successful retry

### Problem

Customers still see **Save failed** after successfully retrying a profile update, leaving them unsure whether their changes took effect.

### Changes

When a retry succeeds, a confirmation replaces any previous failure warning.

### Validation

QA simulated a network interruption in [staging](https://example.com/environments/staging), then retried saving after restoring connectivity.

Status messages during recovery:

| Action | Before | After |
| --- | --- | --- |
| Initial save fails | 🔴 Save failed | 🔴 Save failed |
| Retry succeeds | 🔴 Save failed | 🟢 Changes saved |

### References

- Related: [PR #123: Preserve unsaved profile edits](https://example.com/pull/123)
- Recording: [Profile recovery after a network interruption](https://example.com/recordings/profile-recovery)
```

### Linking supporting references

```markdown
Title: [ACME-319] Keep email preferences in sync after account replication ends

### Problem

Applications that send email rely on account replication to detect changes to customer preferences. Once replication ends, customers could continue receiving emails after opting out.

### Changes

This change lets applications subscribe to `account.updated` events and apply changes to email preferences as soon as customers save them.

### References

Reviewers can verify requirements, design decisions, and implementation dependencies against these sources:

| Reference | Relevance |
| --- | --- |
| [ACME-319](https://example.com/issues/ACME-319) | Defines acceptance criteria for email preference updates. |
| [Account replication retirement](https://example.com/design/account-replication) | Explains why applications must migrate to account events. |
| [Account update event schema](https://example.com/schemas/account-updated) | Specifies which fields identify changes to email preferences. |
| [PR #318](https://example.com/pull/318) | Introduces `account.updated` events that downstream applications consume. |
```

### Live terminal and integration proof (Good and Bad)

**Good (real built binary, live services, inline before-and-after screenshots and recordings, `<details>` only for secondary edge cases):**

```markdown
Title: Fix sender authentication for local desktop tools in `examplectl`

### Problem

The desktop MCP server rejects direct tool calls from `examplectl` because the direct launch path omits the signed app server handshake.

### Changes

This PR starts recognized desktop tools with the signed app server and verifies both executable signatures before launch.

### Demo

Identical prompts ran in the installed `examplectl` `2.4.0` release and this PR build against a live model and the real desktop MCP server:

| Before (installed `2.4.0`) | After (PR build) |
| --- | --- |
| ![Installed examplectl reports sender rejected](./desktop-before.png) | ![PR build returns browser window text and screenshot](./desktop-after.png) |

Before the fix, the live session fails authentication on the desktop tool call.

![](./desktop-before.mp4)

With the fix, the live session authenticates and returns the browser window text.

![](./desktop-after.mp4)

<details>
<summary>Secondary edge cases: disconnected host and unsigned executable</summary>

Stopping the desktop host reports a closed connection without spawning a replacement host, and an unsigned executable fails signature verification before launch.

| Disconnected host | Unsigned executable |
| --- | --- |
| ![Closed connection error without restart](./edge-disconnect.png) | ![Signature check rejects unsigned executable](./edge-signature.png) |

![](./edge-cases.mp4)

</details>
```

**Bad (recording a standalone test client or unit-test runner instead of the real application):**

```markdown
### Validation

A helper script called the local MCP daemon and `go test ./...` passed all 319 tests.

![](./unit-tests.mp4)
```

**Bad (hiding all primary proof inside `<details>` blocks):**

```markdown
### Validation

<details>
<summary>Desktop tool</summary>

![PR build succeeds](./desktop-after.png)

![](./desktop-after.mp4)

</details>
```

**Bad (substituting a custom HTML report or text-only table for before-and-after screenshots and recordings):**

```markdown
### Demo

An HTML summary page displays terminal output from the PR build:

| Check | Result |
| --- | --- |
| Desktop tool | Passed |
```
