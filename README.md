# BDO Node War Score Parser API

This GoFiber API accepts one scoreboard screenshot and runs
`node_war_scoreboard_ocr.py`. It supports a parse-only endpoint and an
authenticated endpoint that normalizes and atomically saves the Node War to
PostgreSQL.

## Setup

Go 1.24 or newer is recommended for this project. Create a Python virtual
environment and install the OCR dependencies:

```sh
python3 -m venv .venv
.venv/bin/pip install -r requirements.txt
go mod download
```

The Python dependencies may download PaddleOCR models the first time the
endpoint runs. By default, English OCR handles the scoreboard structure and
statistics, while family-name crops use `th_PP-OCRv5_mobile_rec`; that model
supports both Thai and English text.

## Run

Set the backend database connection and Supabase Auth configuration. For local
development, copy `.env.example` to `.env` and replace its placeholders:

```sh
cp .env.example .env
```

The service automatically loads `.env` when it exists. Variables already set by
the shell or deployment platform take precedence, and production deployments do
not need an `.env` file.

`DATABASE_URL` is a backend secret and must never be sent to the frontend. Apply
the Supabase migrations before starting the API.

```sh
go run ./cmd
```

The service listens on `:3000` by default. See
[API_RESPONSE_FORMAT.md](API_RESPONSE_FORMAT.md) for the complete success and
error response contract. Upload a screenshot in the multipart field named
`image`:

```sh
curl -X POST \
  -F "image=@/path/to/scoreboard.png" \
  http://localhost:3000/v1/parse
```

The response is the flattened scoreboard JSON produced by the Python script.
Temporary uploads, CSV files, and annotated images are removed after each
request.

Parse-and-save request:

```sh
curl -X POST \
  -H "Authorization: Bearer USER_ACCESS_TOKEN" \
  -F "image=@/path/to/scoreboard.png" \
  http://localhost:3000/v1/node-wars
```

Authenticated batch request:

```sh
curl -X POST \
  -H "Authorization: Bearer USER_ACCESS_TOKEN" \
  -F "images=@/path/to/scoreboard-1.png" \
  -F "images=@/path/to/scoreboard-2.png" \
  http://localhost:3000/v1/node-wars
```

With a bearer token, the Go API verifies the user, accepts the upload, starts a
background goroutine for each image, and immediately returns `202 Accepted`.
Batch uploads return a `jobs` array. Poll each returned `status_url`; when its
status becomes `completed`, use the returned Node War ID to fetch the saved
scoreboard:

```sh
curl -H "Authorization: Bearer USER_ACCESS_TOKEN" \
  http://localhost:3000/v1/node-wars/jobs/JOB_ID

curl -H "Authorization: Bearer USER_ACCESS_TOKEN" \
  http://localhost:3000/v1/node-wars/NODE_WAR_ID
```

The background job normalizes the OCR values and inserts the Node War and all
player rows in one database transaction.

List all Node Wars uploaded by the authenticated account:

```sh
curl -H "Authorization: Bearer USER_ACCESS_TOKEN" \
  http://localhost:3000/v1/node-wars
```

The list contains summaries and player counts. Fetch a Node War by ID when the
frontend needs its complete player scores.

Family names support Thai and Latin text. They are normalized to Unicode NFC
before being stored in PostgreSQL's UTF-8 `text` column; no separate schema or
migration is needed for Thai names.

The `Authorization` header is optional. Without it, `/v1/node-wars` still parses
the image but does not call the database, and returns the OCR JSON with `200 OK`.
A supplied but malformed, invalid, or expired token returns `401 Unauthorized`;
it never silently falls back to an anonymous request. `/v1/parse` remains
available as an explicit parse-only endpoint. When the authenticated user
uploads another scoreboard for an existing war date, the API reuses that Node
War and inserts only family names that are not already stored for it.

Import-job state is held in this Go process and retained for 24 hours by
default. Restarting the process clears queued, processing, and completed job
statuses, but it does not remove scoreboards that have already been committed
to PostgreSQL.

Health check:

```sh
curl http://localhost:3000/healthz
```

## Logging

The API writes structured JSON logs with Zap's sugared logger. Each HTTP request
receives an `X-Request-ID` response header; clients may supply their own
`X-Request-ID`, and the same value is attached to logs across the HTTP,
application-service, and Python OCR layers.

The logged processing milestones include:

- HTTP request start and completion, status, and elapsed time
- authentication mode and token-verification outcome
- accepted upload name and byte size
- background import job ID and status
- OCR worker acquisition and Python process start/completion
- family-name verification, correction, and ambiguity counts
- OCR normalization and parsed player count
- PostgreSQL persistence and the resulting Node War ID

Access tokens, API keys, database connection strings, uploaded image contents,
and OCR JSON contents are not logged.

### Failed parse artifacts

When Python OCR fails or the OCR JSON cannot be normalized, the API preserves
the request artifacts before deleting its temporary upload directory. Each
failure is stored in a separate timestamped directory under `failed/`:

```text
failed/<timestamp>_<id>/
├── image.png
├── diagnostic.json
├── ocr_data.json       # present when OCR returned data
└── partial_output/     # present when Python created partial files
```

`diagnostic.json` records the request ID, failure stage, timestamp, and error.
The archive does not contain access tokens, API keys, database credentials, or
request headers. Database persistence errors are not archived because the image
was parsed successfully. The `failed/` directory is Git-ignored and must be
cleaned according to the deployment's retention policy.

## Configuration

| Environment variable | Default | Meaning |
| --- | --- | --- |
| `PORT` | `3000` | HTTP port used when `HTTP_ADDR` is unset |
| `HTTP_ADDR` | unset | Optional full listen address, such as `127.0.0.1:3000`; takes precedence over `PORT` |
| `DATABASE_URL` | required | Backend-only PostgreSQL connection string |
| `SUPABASE_URL` | required | Supabase project URL used to verify access tokens |
| `SUPABASE_PUBLISHABLE_KEY` | required | Publishable key sent to Supabase Auth |
| `SUPABASE_ANON_KEY` | unset | Legacy fallback when no publishable key is set |
| `PYTHON_BIN` | `.venv/bin/python`, parent `.venv`, or `python3` | Python executable |
| `OCR_SCRIPT` | `node_war_scoreboard_ocr.py` | OCR script path |
| `OCR_LANG` | `en` | PaddleOCR language for scoreboard structure and initial statistics |
| `OCR_CELL_RECOGNITION_MODEL` | `PP-OCRv6_medium_rec` | Model for suspicious numeric/time cells |
| `OCR_FAMILY_RECOGNITION_MODEL` | `th_PP-OCRv5_mobile_rec` | Thai/English model for every family-name crop |
| `CLASS_ICONS_DIR` | `assets/class_icons` | Class templates and manifest |
| `FAILED_OUTPUT_DIR` | `failed` | Local directory for failed images, diagnostics, OCR data, and partial output |
| `MAX_UPLOAD_MB` | `25` | Maximum individual image and approximate combined multipart payload size |
| `MAX_BATCH_IMAGES` | `10` | Maximum images in one authenticated batch |
| `OCR_TIMEOUT` | `10m` | Maximum queue plus OCR time |
| `OCR_CONCURRENCY` | `1` | Maximum simultaneous Python OCR processes |
| `IMPORT_JOB_RETENTION` | `24h` | How long finished in-memory import jobs remain pollable |

`OCR_CONCURRENCY=1` is intentional: every PaddleOCR process loads multiple
models and can use substantial memory. Increase it only after measuring the
server's available RAM.

## Architecture

The Go service uses hexagonal architecture so the application core is isolated
from HTTP and Python process details:

```text
cmd/main.go                              composition root
internal/core/ports/                     inbound and outbound contracts
internal/core/services/                  application use cases
internal/core/domain/                    normalization and persisted models
internal/adapters/inbound/httpapi/       Fiber routes and upload handling
internal/adapters/outbound/pythonocr/    Python OCR process adapter
internal/adapters/outbound/failurearchive/ failed image and OCR-data archive
internal/adapters/outbound/postgres/     transactional persistence adapter
internal/adapters/outbound/supabaseauth/ access-token verification adapter
internal/config/                         environment and path configuration
```

Dependencies point toward `internal/core`: the HTTP adapter invokes inbound use
case ports, while application services invoke the `OCREngine` and
`NodeWarRepository` outbound ports. `cmd/main.go` creates the concrete adapters
and wires them together.

The authenticated, backend-owned persistence design is documented in
[`docs/backend-persistence-plan.md`](docs/backend-persistence-plan.md).
