# Persistent Image Processing Status Implementation Plan

## Goal

Replace the existing in-memory import-job status map with PostgreSQL-backed
storage while preserving the current asynchronous image-processing behavior.

The request lifecycle will be:

```text
Upload image
  -> insert job as queued
  -> return 202 with job ID
  -> background worker marks processing
  -> run OCR and save Node War
  -> mark completed with node_war_id
     or failed with safe error details
```

The current polling endpoint can remain compatible:

```text
GET /v1/node-wars/jobs/:jobID
```

## 1. Extend the job domain model

Update `internal/core/domain/import_job.go` to expose the stored filename and
last update time:

```go
type ImportJob struct {
    ID               string            `json:"job_id"`
    OriginalFilename string            `json:"original_filename"`
    Status           ImportJobStatus   `json:"status"`
    SubmittedAt      time.Time         `json:"submitted_at"`
    StartedAt        *time.Time        `json:"started_at,omitempty"`
    FinishedAt       *time.Time        `json:"finished_at,omitempty"`
    UpdatedAt        time.Time         `json:"updated_at"`
    Result           *ImportedNodeWar  `json:"result,omitempty"`
    Error            *ImportJobFailure `json:"error,omitempty"`
}
```

Continue using the existing states:

- `queued`
- `processing`
- `completed`
- `failed`

The external response can otherwise remain compatible with the current API.

## 2. Add an import-job repository port

Add a dedicated persistence interface rather than mixing SQL into the job
service:

```go
type ImportJobRepository interface {
    CreateImportJob(
        ctx context.Context,
        ownerID string,
        originalFilename string,
    ) (domain.ImportJob, error)

    MarkImportJobProcessing(
        ctx context.Context,
        ownerID string,
        jobID string,
    ) error

    MarkImportJobCompleted(
        ctx context.Context,
        ownerID string,
        jobID string,
        nodeWarID string,
    ) error

    MarkImportJobFailed(
        ctx context.Context,
        ownerID string,
        jobID string,
        failure domain.ImportJobFailure,
    ) error

    GetImportJob(
        ctx context.Context,
        ownerID string,
        jobID string,
    ) (domain.ImportJob, error)

    ListImportJobs(
        ctx context.Context,
        ownerID string,
    ) ([]domain.ImportJob, error)
}
```

Every read and update must use both `job_id` and `user_id`. State changes
should also be conditional so invalid transitions cannot overwrite terminal
states. For example:

```sql
update public.node_war_import_jobs
set status = 'processing',
    started_at = now(),
    updated_at = now()
where id = $1
  and user_id = $2
  and status = 'queued';
```

## 3. Implement the port in the PostgreSQL adapter

The existing `postgres.Repository` can implement `ImportJobRepository`.

For completed jobs, `GetImportJob` should join `node_wars` and calculate the
player count so the existing `result` object can still be returned:

```sql
select
    job.id,
    job.original_filename,
    job.status,
    job.submitted_at,
    job.started_at,
    job.finished_at,
    job.updated_at,
    job.error_code,
    job.error_message,
    nw.id,
    nw.war_date,
    nw.result,
    nw.ocr_metadata,
    (
        select count(*)
        from public.node_war_players player
        where player.node_war_id = nw.id
    )
from public.node_war_import_jobs job
left join public.node_wars nw on nw.id = job.node_war_id
where job.id = $1
  and job.user_id = $2;
```

Map a missing or unowned job to a domain-level not-found error. Do not expose
raw database errors to API clients.

## 4. Replace the in-memory job map

Refactor `internal/core/services/import_jobs.go` so it no longer contains:

- `sync.Mutex`
- The `jobs` map
- `pruneLocked`
- The in-memory `update` method

The service becomes:

```go
type ImportJobs struct {
    importer   ports.ScoreboardImportUseCase
    repository ports.ImportJobRepository
    logger     ports.Logger
}
```

Because creating the queued database record can fail, `Enqueue` must accept a
context and return an error:

```go
Enqueue(
    ctx context.Context,
    ownerID string,
    imagePath string,
    originalFilename string,
    requestID string,
    cleanup func(),
) (domain.ImportJob, error)
```

The request context is used only to insert the initial job. The background
worker should continue using a new background context so it is not cancelled
when the HTTP response is sent.

After creating the record, `Enqueue` starts the existing goroutine. Inside the
worker:

```go
repository.MarkImportJobProcessing(...)
result, err := importer.ImportScoreboard(...)

if err != nil {
    repository.MarkImportJobFailed(...)
    return
}

repository.MarkImportJobCompleted(..., result.ID)
```

`Get` should read directly from PostgreSQL instead of consulting process
memory.

## 5. Preserve the real uploaded filename

The HTTP handler currently passes `filepath.Base(upload.imagePath)`, which is
the generated temporary filename and may differ from the filename selected by
the user.

Extend `stagedUpload`:

```go
type stagedUpload struct {
    imagePath        string
    originalFilename string
    cleanup          func()
}
```

Populate `originalFilename` from `multipart.FileHeader.Filename`. Before
storing it:

- Apply `filepath.Base`.
- Remove control characters.
- Enforce a reasonable maximum length, such as 255 characters.
- Reject or replace an empty result.

Pass this filename to both the import-job record and Node War normalization so
`node_wars.source_file` also reflects the uploaded name.

## 6. Handle job-creation failures correctly

The server must not return `202 Accepted` unless it successfully created the
queued database record.

For a single upload:

- If job creation succeeds, start the worker and return `202`.
- If job creation fails, clean up the temporary image and return `500`.

For a batch, create all queued records in one database transaction before
starting any workers. This prevents a batch from being partially accepted when
one job insert fails.

One possible interface is a `CreateImportJobs` repository method that accepts
all validated filenames and returns the created job records in matching order.

## 7. Add a job-list endpoint

The existing endpoint works only when the frontend still has a particular job
ID:

```text
GET /v1/node-wars/jobs/:jobID
```

Add an owner-scoped listing endpoint so the UI can recover after a refresh:

```text
GET /v1/node-wars/jobs
```

It should return the authenticated user's recent jobs ordered by
`submitted_at desc`. Pagination or a conservative default limit should be used
to prevent an unbounded response.

Example response:

```json
{
  "jobs": [
    {
      "job_id": "6dff6581-a350-48d8-9222-7e63a959991b",
      "original_filename": "node-war-2026-08-12.png",
      "status": "processing",
      "submitted_at": "2026-08-12T10:00:00Z",
      "started_at": "2026-08-12T10:00:00.015Z",
      "updated_at": "2026-08-12T10:00:00.015Z"
    }
  ],
  "count": 1
}
```

## 8. Handle application restarts

Persisting job status does not make the current worker resumable. Uploaded
images are staged in temporary directories, so a worker interrupted by an
application restart cannot continue processing its image.

As an initial recovery policy, mark abandoned jobs as failed during startup:

```sql
update public.node_war_import_jobs
set status = 'failed',
    error_code = 'worker_interrupted',
    error_message = 'Image processing was interrupted',
    finished_at = now(),
    updated_at = now()
where status in ('queued', 'processing');
```

This should happen before the HTTP server starts accepting uploads.

True retry support requires storing uploaded images in durable storage, such
as Supabase Storage, and using a durable job queue. That can be implemented
later without changing the basic job schema.

## 9. Consider atomic completion

In the basic implementation, saving a Node War and marking its job completed
are separate database operations. A process crash between those operations
could leave a successfully saved Node War attached to a job that still says
`processing`.

The stronger implementation completes both operations in the same PostgreSQL
transaction:

1. Insert or locate the Node War.
2. Insert its players.
3. Update the job to `completed` with the resulting `node_war_id`.
4. Commit the transaction.

This will require passing the job ID into the persistence portion of the
importer or adding a repository method dedicated to completing an import.

Atomic completion is recommended, but it can follow the initial persistent
status implementation if minimizing the first change is more important.

## 10. Tests

Add or update tests for:

- Creating a queued job.
- Transitioning `queued -> processing -> completed`.
- Transitioning `queued -> processing -> failed`.
- Rejecting invalid state transitions.
- Returning the completed Node War summary.
- Keeping jobs invisible to a different owner.
- Listing jobs newest first.
- Preserving the original filename.
- Cleaning temporary files after completion or failure.
- Returning an error and cleaning files when job creation fails.
- Handling batch job creation atomically.
- Marking interrupted jobs failed during startup.
- Maintaining the current safe public error codes and messages.

## Recommended implementation order

1. Add the domain changes and repository port.
2. Implement PostgreSQL job operations.
3. Refactor `ImportJobs` away from the in-memory map.
4. Preserve original uploaded filenames.
5. Update the HTTP handler and dependency wiring.
6. Add `GET /v1/node-wars/jobs`.
7. Add startup reconciliation for interrupted jobs.
8. Add atomic completion if it is not included initially.
9. Update unit tests and API documentation.

## Expected result

The API remains polling-based and existing clients using `status_url` continue
to work. Job status survives page reloads and application restarts, each image
in a batch has its own status record, and users can retrieve only their own
processing history.
