# R2 OCR Queue Implementation Plan

## Summary

Implement a durable OCR queue using the existing `node_war_import_jobs` table
as the queue, private Cloudflare R2 objects as image payloads, and a fixed Go
worker pool.

Locked decisions:

- Extend the unapplied `20260812150000_add_username_login.sql` migration.
- Preserve the public statuses: `queued`, `processing`, `completed`, and
  `failed`.
- Use global FIFO ordering.
- Enforce configurable limits of 50 active jobs per user and 1,000 globally.
- Retry transient failures up to three total attempts.
- Keep failed images privately for three days.
- Keep successfully processed images privately for thirty days.
- Keep `/v1/parse` synchronous and share the same OCR concurrency limiter.
- Read `OCR_CONCURRENCY` from the environment; the fixed worker count equals
  this value, with the existing default of one.
- Queue waiting has no timeout; `OCR_TIMEOUT` starts only after an OCR slot is
  acquired.
- Use PostgreSQL `LISTEN/NOTIFY` for immediate queue wake-ups and a 60-second
  poll only as a missed-notification fallback.
- Use AWS SDK for Go v2 with R2's S3-compatible endpoint.

## Implementation Changes

### 1. Extend the database queue

Add these columns to `node_war_import_jobs`:

```sql
image_object_key text not null unique,
image_size_bytes bigint not null
    check (image_size_bytes >= 0),
attempt_count integer not null default 0
    check (attempt_count >= 0),
available_at timestamptz not null default now(),
worker_id text,
claim_token uuid,
lease_expires_at timestamptz,
image_delete_after timestamptz,
image_deleted_at timestamptz
```

`image_size_bytes` records the validated source image size. Retained storage
tracked by the application can be calculated without listing R2 objects:

```sql
select coalesce(sum(image_size_bytes), 0)
from public.node_war_import_jobs
where image_deleted_at is null;
```

This is the application's logical storage total. It can temporarily differ
from R2's physical bucket usage while an object is being copied between
prefixes, while lifecycle deletion is pending, or when an orphan exists.

Replace the current active-job index with:

```sql
create index node_war_import_jobs_queue_idx
on public.node_war_import_jobs (available_at, submitted_at)
where status = 'queued';

create index node_war_import_jobs_lease_idx
on public.node_war_import_jobs (lease_expires_at)
where status = 'processing';
```

Keep the four existing external statuses. Their meanings will be:

- `queued`: safely stored in R2 and waiting for a worker.
- `processing`: claimed by a worker; may be downloading, waiting for OCR,
  running OCR, or saving.
- `completed`: Node War persistence committed.
- `failed`: non-retryable failure or all attempts exhausted.

`started_at` continues to mean overall processing began when the worker
claimed the job. Retry transitions clear it before returning the job to
`queued`.

Claim jobs atomically using `FOR UPDATE SKIP LOCKED`, ordered by
`available_at, submitted_at`. Claiming must:

- Change `queued` to `processing`.
- Increment `attempt_count`.
- Generate a new `claim_token`.
- Set `worker_id`, `started_at`, and `lease_expires_at`.
- Return the job ID, owner ID, filename, object key, attempt count, and claim
  token.

Every heartbeat, retry, failure, and completion update must require both the
job ID and current claim token. A stale attempt updating zero rows must abandon
its result.

Modify atomic Node War completion so that saving the Node War, saving players,
and changing the job to `completed` remain one transaction and additionally
validate the claim token. Completion clears worker ownership and lease
columns.

Remove `FailInterruptedImportJobs`. Queued jobs survive restarts, and only
expired processing leases are recovered.

### 2. Add R2 storage and durable enqueueing

Add an object-storage port supporting:

```go
type ObjectStore interface {
    PutFile(ctx context.Context, key, path, contentType string) error
    DownloadFile(ctx context.Context, key, destination string, maxBytes int64) error
    Copy(ctx context.Context, sourceKey, destinationKey string) error
    Delete(ctx context.Context, key string) error
}
```

Implement it with AWS SDK for Go v2:

- Static R2 access key and secret.
- R2 API endpoint as the S3 base endpoint.
- Region `auto`.
- Private bucket only.
- No presigned URLs or credentials returned by the API.
- Verify bucket access during startup with a bounded context.
- Treat deletion of an already-missing object as successful.

Use backend-generated keys:

```text
imports/pending/{user_id}/{job_id}/source.{detected_extension}
imports/completed/{yyyy-mm-dd}/{user_id}/{job_id}/source.{detected_extension}
imports/failed/{yyyy-mm-dd}/{user_id}/{job_id}/source.{detected_extension}
```

Refactor enqueueing:

1. Authenticate and validate the multipart uploads as today.
2. Perform a preliminary active-job capacity check.
3. Generate UUID job IDs and R2 keys in Go.
4. Record each validated file's byte size and upload it to R2.
5. In one PostgreSQL transaction:
   - Acquire global and per-user transaction advisory locks in that order.
   - Recheck active counts.
   - Reject the entire batch if it would exceed 50 per user or 1,000 globally.
   - Insert every job as `queued` with its fixed ID and object key.
6. In the same transaction, call
   `pg_notify('node_war_import_jobs', '')`; PostgreSQL delivers one
   notification after the batch commit.
7. Forward local and PostgreSQL notifications into one non-blocking,
   capacity-one Go wake channel and return `202`.
8. Remove all request-local temporary files.

The authoritative capacity check occurs inside the insertion transaction. The
preliminary check only avoids unnecessary R2 uploads.

Compensation rules:

- If one batch upload fails, delete all objects uploaded for that batch.
- If capacity rechecking or insertion fails, delete all uploaded objects.
- If compensating deletion fails, log the keys for the orphan sweeper.
- Do not insert a claimable row before its image upload succeeds.
- A batch is accepted entirely or rejected entirely.

Map queue-capacity rejection to HTTP `429`:

```json
{
  "error": "image processing queue is full",
  "code": "queue_full"
}
```

Keep all successful response bodies and status-polling endpoints compatible.

### 3. Replace per-image goroutines with fixed workers

Refactor `ImportJobs.Enqueue` so it uploads and records jobs but never calls
`go s.run(...)`.

Create a worker manager with:

- Exactly `OCR_CONCURRENCY` long-lived workers.
- A buffered `chan struct{}` with capacity one.
- A dedicated PostgreSQL connection executing
  `LISTEN node_war_import_jobs`.
- A 60-second PostgreSQL polling fallback.
- An immediate queue check after `LISTEN` succeeds at startup, avoiding the
  notification-registration race.
- Automatic listener reconnection with exponential backoff.
- A recovery loop running once per minute.
- Exponential database-error backoff with jitter.
- Application-context cancellation and graceful shutdown support.

Worker behavior:

```text
wait for wake signal, retry-due timer, 60-second fallback, or startup
    -> claim oldest eligible job
    -> send another coalesced wake signal for idle peers
    -> start lease heartbeat
    -> download image from R2 to a private temporary directory
    -> validate downloaded size and signature
    -> call importer
    -> complete, retry, or fail job
    -> clean temporary directory
    -> immediately try to claim another job
```

The channel contains no job data. If full, additional signals are discarded
safely because PostgreSQL contains the durable jobs. Workers keep claiming
while backlog exists.

After a worker claims a job, it sends another local coalesced wake signal
before processing so another idle worker can help drain the backlog. After
finishing a job, it immediately attempts another claim without waiting for a
notification or fallback poll.

When no job is currently eligible but queued retries have a future
`available_at`, query the earliest value and arm an in-process timer for that
instant. The 60-second poll remains the durability fallback if that timer or a
notification is lost during restart. `NOTIFY` never contains job data and is
never treated as the durable queue.

Use a one-minute heartbeat and fifteen-minute lease. Heartbeat continues
during download, OCR-slot waiting, OCR, normalization, and persistence.

Recovery behavior:

- Requeue an expired processing job when `attempt_count < 3`.
- Mark it failed with `worker_interrupted` when attempts are exhausted.
- Clear ownership, lease, and `started_at` when requeueing.
- Set `available_at` using retry backoff.
- Run recovery at startup and every minute.
- Never fail ordinary queued jobs during restart.

Retry policy:

- First transient failure: retry after 10 seconds.
- Second transient failure: retry after 60 seconds.
- Third failure: terminal `failed`.

Retry:

- Temporary R2/network errors.
- R2 throttling or server errors.
- Python process launch or unexpected infrastructure failures.
- Worker interruption or lease expiration.
- Retryable database connectivity errors before a confirmed commit.

Do not retry:

- Unsupported or corrupt image data.
- Missing source object.
- Unprocessable scoreboard output.
- Invalid normalized OCR values.
- OCR timeout.
- Claim-token ownership conflicts.

A database failure while recording a retry is left to lease recovery.

### 4. OCR timing, retention, lifecycle, and configuration

Move timeout ownership into the shared Python OCR runner:

1. Wait for the runner's existing semaphore using the caller context.
2. After acquiring the semaphore, create
   `context.WithTimeout(..., OCR_TIMEOUT)`.
3. Start the Python process with that context.
4. Release the semaphore after the process exits.

Remove timeout creation from both `Scoreboard.ParseScoreboard` and
`Importer.ImportScoreboard`. This keeps `/v1/parse` and background imports
under one limiter while ensuring slot waiting does not consume `OCR_TIMEOUT`.

For background jobs, waiting uses the application lifecycle context and
therefore has no queue timeout. For `/v1/parse`, waiting remains bound to the
HTTP request context.

Terminal object handling:

- On completion, copy the pending object to `imports/completed/...`. The
  atomic completion transaction records the resulting key and sets
  `image_delete_after = finished_at + 30 days`, then the worker deletes the
  pending copy.
- On terminal failure, copy the pending object to `imports/failed/...`. The
  conditional failure update records the resulting key and sets
  `image_delete_after = finished_at + 3 days`, then the worker deletes the
  pending copy.
- If either retention copy fails, still record the terminal job using the
  existing pending key and the same retention deadline. The cleanup worker
  will delete that object when it becomes due.
- If a database transition fails after a copy, delete the new retention copy
  and leave the pending object for the current valid owner or lease recovery.
- Storage cleanup failure never changes a completed or failed job back to
  another status.
- Apply an R2 thirty-day lifecycle rule to `imports/completed/` and a
  three-day lifecycle rule to `imports/failed/` as safety nets.
- Never apply short expiration to `imports/pending/`, because queue waiting is
  unlimited.
- Prune existing local OCR diagnostic archives after three days as well.

Add an hourly retention cleanup pass and a daily orphan pass:

- Delete terminal-job objects where `image_deleted_at` is null and
  `image_delete_after <= now()`; treat an already-missing R2 object as
  successful, then set `image_deleted_at = now()`.
- List pending objects older than 24 hours, check whether each key belongs to
  an active database job, and delete only objects with no matching job.
- Process paginated batches so cleanup does not load the entire bucket into
  memory.

The application cleanup pass is authoritative for `image_deleted_at`. R2
lifecycle rules are secondary safeguards because lifecycle expiration may be
applied after the nominal expiration time and cannot update PostgreSQL.

Add and document these settings:

```text
R2_API_ENDPOINT=
R2_ACCESS_KEY_ID=
R2_SECRET_ACCESS_KEY=
R2_BUCKET=YOUR_R2_BUCKET_NAME
R2_OBJECT_PREFIX=imports
R2_IO_TIMEOUT=1m

QUEUE_POLL_INTERVAL=60s
QUEUE_LEASE_DURATION=15m
QUEUE_HEARTBEAT_INTERVAL=1m
QUEUE_RECOVERY_INTERVAL=1m
QUEUE_MAX_ATTEMPTS=3
MAX_QUEUED_JOBS_PER_USER=50
MAX_QUEUED_JOBS_GLOBAL=1000
FAILED_IMAGE_RETENTION=72h
COMPLETED_IMAGE_RETENTION=720h
IMAGE_CLEANUP_INTERVAL=1h
SHUTDOWN_TIMEOUT=30s

# OCR_CONCURRENCY=1
OCR_TIMEOUT=10m
```

`R2_TOKEN` is not used by the S3 adapter. Validate all duration/count
relationships during startup and never log secrets.

Replace blocking server startup with signal-aware orchestration:

- Start workers before accepting HTTP traffic.
- On SIGINT/SIGTERM, stop accepting requests and stop claiming new jobs.
- Give active jobs up to 30 seconds to finish.
- Cancel remaining workers after the grace period.
- Leave unfinished processing jobs for lease recovery.

Preserve existing job response fields. Queue internals—object keys, image
sizes, retention timestamps, claim tokens, worker IDs, leases, and attempt
counts—must not be added to public JSON.

## Test and Acceptance Plan

Add unit and repository coverage for:

- Batch enqueue uploads all objects before inserting rows.
- R2 or database failure compensates previously uploaded objects.
- Enqueue records the exact validated `image_size_bytes` value.
- Queue capacity is rechecked transactionally and rejects the whole batch.
- FIFO claim returns the oldest eligible job.
- Future `available_at` jobs are skipped.
- Concurrent workers cannot claim the same row.
- Claim increments attempts and creates a unique token.
- A stale token cannot heartbeat, retry, fail, or complete.
- Expired leases requeue or fail according to attempt count.
- Retry backoff is 10 seconds, then 60 seconds.
- Invalid images and OCR timeouts do not retry.
- One PostgreSQL notification is emitted only after a batch transaction
  commits.
- The listener registers before the startup queue scan and reconnects after a
  connection loss.
- A notification wakes workers promptly, while the 60-second fallback finds
  work after a missed notification.
- A queued retry wakes at its next `available_at` without requiring rapid
  polling.
- Wake notifications reduce latency but never carry job data.
- A large database backlog does not create per-job goroutines.
- OCR timeout begins after semaphore acquisition.
- `/v1/parse` and workers respect one combined concurrency limit.
- Completion remains atomic with Node War persistence.
- Completed images move to their retention prefix for thirty days.
- Failed images move to their retention prefix for three days.
- Cleanup sets `image_deleted_at` only after deletion succeeds or the object
  is confirmed missing.
- Current tracked storage sums only rows whose `image_deleted_at` is null.
- Retention cleanup failure does not change a terminal job's status.
- Temporary directories are removed on all success and failure paths.
- Shutdown leaves queued jobs untouched and processing jobs recoverable.
- Job detail/list endpoints remain owner-scoped and API-compatible.
- Queue-full requests return `429` and do not leave database or R2 artifacts.

Verification commands:

```text
go test ./...
go test -race ./...
```

Run an environment-gated R2 integration test that uploads, downloads, verifies,
copies, and deletes a temporary object. It must use a unique test prefix and
clean up after itself.

Manual acceptance scenarios:

1. Queue multiple images with one worker and verify sequential processing.
2. Restart while jobs are queued and verify they resume.
3. Kill the app during OCR and verify lease-based retry.
4. Run two app instances and verify no duplicate claim.
5. Fill the per-user/global limits and verify whole-batch `429`.
6. Occupy the OCR slot with `/v1/parse` and verify the background job waits
   without consuming its OCR timeout.
7. Confirm completed images remain for thirty days and failed images remain
   for three days, after which cleanup sets `image_deleted_at`.
8. Disconnect the PostgreSQL listener and verify the 60-second fallback still
   discovers queued work.

Implementation is complete when these scenarios pass, existing API tests
remain green, no code path starts one goroutine per queued image, and queued
work survives process restarts with its R2 payload intact.
