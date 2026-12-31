# Writing Examples

These examples accompany the corpus writing rules and match each section heading in `writing/RULE.md`.

## General Rules

### Evaluating "the" for unfamiliar subjects

Bad example: "The worker retries the job after updating the checkpoint."

Good example: "A background sync worker retries a failed job after updating a local checkpoint file. The worker reads that checkpoint file on startup."

### Plain language and active voice

Bad example: "The subsystem commences initialization subsequent to database connectivity establishment."

Good example: "<Xyz> service only starts after connecting to the database."

Bad example: "The migration is executed by the worker after the checkpoint is written."

Good example: "<Xyz> worker saves a checkpoint before running the migration to resume after a failure."

Bad example: "The system performs cache harmonization to maintain data freshness."

Good example: "<Xyz> service updates cached records when the database changes."

### Direct claims without dramatic setup

Bad example: "There are many ways to build an index. This is not one."

Good example: "This approach scans the source records for every query without building a reusable index."

### Connected prose without fragmented contrast

Bad example: "Performance is not the issue. Correctness is the issue."

Bad example: "The problem affects correctness."

Good example: "The index can return outdated results because source record updates do not invalidate existing entries."

Bad example: "The cache does not store the original data. The database does."

Good example: "The database stores the original records and the cache stores temporary copies to reduce repeated queries."

### Concise prose with necessary context

Bad example: "The cleanup worker checks for expired records every two minutes and removes them from the database, which prevents expired records from accumulating indefinitely."

Good example: "The cleanup worker deletes expired database records every two minutes."

Bad example: "The application reads `DATABASE_URL` during startup to establish its database connection, configure valid credentials before starting the service."

Good example: "Set `DATABASE_URL` to a valid connection string before starting the service."

Bad example: "The API checks the required fields before accepting a request and returns a validation error that identifies any missing fields for callers to correct the request."

Good example: "The API rejects requests with missing required fields and identifies those fields in the error response."

### Behavior and decision questions

Bad example: "The cleanup code selects volumes."

Good example: "The cleanup code checks whether each volume name starts with the data disk prefix."

Bad example: "Decide which rules to enable."

Good example: "Should the `env` rule keep auditing or start blocking commands?"

### Measurements and enumerations in tables and lists

Bad example: "The first run took 120 ms, the second took 95 ms, and the third took 87 ms."

Good example:

Query execution times:

| Run | Duration |
| --- | --- |
| 1 | 120 ms |
| 2 | 95 ms |
| 3 | 87 ms |

Bad example: "The system supports JSON, YAML, and TOML."

Good example:

Supported configuration formats:

- JSON
- YAML
- TOML

### Introducing tables and caveats

Bad example: "A LAN client used ISP-1 for a public speed test. The test did not measure faster links or isolate the cause of the lower download result."

Good example (fictional):

The test checks ISP-1's download speed against its advertised rate.

Test results:

| Device | Connection | Test service | Advertised download | Measured download |
|---|---|---|---|---|
| Laptop `lab01` | ISP-1 | Ookla Speedtest | 900 Mbps | 420 Mbps |

## Give each page one purpose

Bad example:

> # How search indexing works
>
> The index maps search terms to records and lets queries find matches without scanning the dataset. To rebuild the index, stop the indexing worker and run `searchctl rebuild`.

Good example (explanation):

> # How search indexing works
>
> The index maps search terms to records and lets queries find matches without scanning the dataset. The indexing worker updates these mappings when source records change.

Good example (how-to):

> # Rebuild the search index
>
> Rebuilding the index interrupts indexing. Perform this procedure during a maintenance window.
>
> 1. Stop the indexing worker.
> 2. Run `searchctl rebuild`.
> 3. Restart the indexing worker after the rebuild finishes.
>
> If the rebuild fails, delete the incomplete index before retrying.

Bad example:

> # Configuration reference
>
> `INDEX_BATCH_SIZE` controls the number of records per batch and defaults to 500. Increase it to 1000 and restart the service to improve throughput.

Good example (reference):

> # Configuration reference
>
> | Setting | Default | Description |
> |---|---|---|
> | `INDEX_BATCH_SIZE` | 500 | Maximum records processed per batch |

## Use the existing document structure

When the repository already stores maintenance procedures under `docs/maintenance`:

Bad example: `docs/platform/operations/search/rebuild.md`

Good example: `docs/maintenance/rebuild-search-index.md`

When preparation, execution, and verification form one procedure:

Bad example:

- `docs/search/rebuild/prepare.md`
- `docs/search/rebuild/execute.md`
- `docs/search/rebuild/verify.md`

Good example: `docs/search/rebuild.md`, containing the preparation, execution, and verification steps.

When the repository already separates explanations from how-to guides:

Bad example: `docs/explanation/rebuild-search-index.md`

Good example: `docs/how-to/rebuild-search-index.md`

## Give each fact one home

Bad example (setup guide):

> The connection timeout defaults to 30 seconds. Set `REQUEST_TIMEOUT` to 30 seconds unless the upstream service needs more time.

Bad example (troubleshooting guide):

> Requests time out after 30 seconds by default. Increase `REQUEST_TIMEOUT` when upstream responses are slow.

Good example (configuration reference):

> | Setting | Default | Description |
> |---|---|---|
> | `REQUEST_TIMEOUT` | 30 seconds | Maximum time to wait for an upstream response |

Good example (troubleshooting guide):

> If upstream requests time out, inspect the upstream service logs to identify slow operations before adjusting the timeout.

Bad example:

> The indexer processes 500 records per batch, uses four workers, and retries failed batches three times.

Good example:

> The indexer processes records in batches to let workers retry failed work without rebuilding the complete index.

Bad example:

> Previously, the indexer scanned every source record before the project introduced incremental indexing, which replaced full scans with change tracking.

Good example:

> The indexer tracks source record changes and updates the affected entries without scanning the complete dataset.

## Link only when needed

Bad example:

> The request validator lives in `src/api/validate.ts`, which contains the logic for checking required fields before accepting requests.

Good example:

> The API rejects requests with missing required fields and identifies them in the error response.

Bad example:

> Before modifying the writing requirements, open `corpus/rules/writing/RULE.md`.

Good example (from a repository-root document):

> Before modifying the writing requirements, read [RULE.md](corpus/rules/writing/RULE.md).

Bad example:

> The parser converts input records into structured fields. For more details about validation, see the parser implementation.

Good example:

> The parser converts input records into structured fields and rejects values that do not match the expected schema.

## Structure for the reader's task

Bad example:

> # Database
>
> 1. Run `app start`.
> 2. Check the startup logs.
>
> Before performing these steps, configure `DATABASE_URL` with valid credentials because the service requires a database connection during startup.

Good example:

> # Start the service
>
> Configure the database connection before starting the service.
>
> 1. Set `DATABASE_URL` to a valid connection string.
> 2. Run `app start`.
> 3. Check the startup logs for database connection errors.

Bad example:

> To rebuild the index, stop the worker, delete the existing index files, run the rebuild command, and restart the worker after the rebuild finishes.

Good example:

> ## Rebuild the search index
>
> Stop the indexing worker before deleting the index files to prevent writes during the rebuild.
>
> 1. Stop the indexing worker.
> 2. Delete the existing index files.
> 3. Run the index rebuild command.
> 4. Restart the indexing worker.

Bad example:

```go
// Accept requests without a version header for older clients.
// Compatibility tests cover this fallback, which can be removed
// after all supported clients include the header.
```

Good example (runtime constraint):

```go
// Accept requests without a version header because older
// supported clients still omit it.
```

Good example (removal condition):

```go
// Remove this fallback after the minimum supported client
// version always sends a version header.
```

Bad example:

> ## Important notes
>
> The service requires database credentials, the worker retries failed jobs, and the default batch size is 500.

Good example:

> ## Configure database credentials
>
> Set `DATABASE_URL` to a connection string that permits the service to read and update the required tables.

## Editing

When the maximum upload size changes from 10 MB to 25 MB:

Original:

> The API accepts uploads up to 10 MB and leaves the original file unchanged if an upload fails, allowing the client to retry safely.

Bad example:

> The API accepts uploads up to 25 MB.

Good example:

> The API accepts uploads up to 25 MB and leaves the original file unchanged if an upload fails, allowing the client to retry safely.

When the retry limit changes from two attempts to three:

Original:

> The worker retries each failed job twice before marking it as failed, and operators can retry the job after correcting the underlying error.

Bad example:

> The worker automatically retries failed jobs several times before operators need to investigate.

Good example:

> The worker retries each failed job three times before marking it as failed, and operators can retry the job after correcting the underlying error.

When a cleanup interval changes from one minute to two minutes:

Original:

> The cleanup worker deletes expired database records every minute.

Bad example:

> The system manages record expiration through a background process that periodically removes old database entries.

Good example:

> <Xyz> cleanup worker deletes expired database records every two minutes.

## Write for the reader’s visible context

Bad example (depends on chat context):

> In that timeout example, request A fails either way, and the next retry caches the permission error for 5 seconds.

Good example (stands on its own):

> Suppose request A has 2 seconds left in its 30-second timeout when it starts a slow cache refresh, and request B waits on the same refresh. Two seconds later, request A times out and cancels the refresh. Even so, request A fails either way, and only one waiting request starts the next refresh, which caches any failure such as a permission error for 5 seconds.

## Explain what happens and when

1. Say what the person does, what happens automatically, and what they see next.
   - Bad example: “The student enters the waitlist flow.”
   - Good example: “In the test app, a student opens a full class and taps **Join waitlist**. KilnBook saves their place and shows **You’re on the waitlist**.”
2. State what Product asked for and cite the decision or design. Verify current behavior separately.
   - Bad example: “Students can now join full classes from the booking page.”
   - Good example: “In the *Class Waitlists* brief, Product asked for a **Join waitlist** button when a class is full. Today, students using the production app still see **Sold out**.”
3. Say what already exists and what each change adds. Before claiming one PR must merge first, name the code the other PR needs and explain what would fail without it.
   - Bad example: “The API work has to ship before the button.”
   - Good example: “KilnBook’s API already reports how many seats are left and accepts waitlist signups. PR #42 uses both to add the button. PR #41 adds a count of students waiting. PR #42 can merge first because the button never reads that count.”
4. Name the trigger, the condition the code checks, and the result for each relevant case.
   - Bad example: “KilnBook checks waitlist eligibility.”
   - Good example: “When a student opens a class with waitlists enabled, KilnBook checks how many seats are left. With zero seats, it shows **Join waitlist**. With seats available, it shows **Book a seat**.”
5. State the environment and any flag or version that changes the conclusion. Report the value you verified and label assumptions about what happens later. Say *merged*, *deployed*, or *enabled* when “shipped” could mean more than one.
   - Bad example: “Waitlists shipped yesterday.”
   - Good example: “The team merged PR #42 yesterday, and production is running that version. At 9 AM, QA had waitlists enabled and production had them disabled. If the production flag stays off, students will still see **Sold out** after merging PR #41.”
6. Check assumptions before recommending an action or declaring a blocker. Inspect the workflow to see what runs automatically and what requires a person. Check the run for the specific change before claiming it finished.
   - Bad example: “Both PRs merged. Ask Infrastructure to apply Terraform, then ask the booking team to deploy.”
   - Good example: “Merging an infrastructure PR automatically starts Terraform apply. Merging a service PR automatically starts deployment. The apply for KilnBook’s waitlist table succeeded at 9:04 AM, and the booking service deployment finished at 9:08 AM.”
