# API Response Format

This document describes the JSON returned by the current Go HTTP API.

All responses use `Content-Type: application/json`. Every response also has an
`X-Request-ID` header. A client may provide this header; otherwise, the API
generates a UUID. The request ID can be used to correlate a frontend error with
the server logs.

## Route summary

| Method | Route | Authentication | Success response |
| --- | --- | --- | --- |
| `GET` | `/healthz` | None | `200` health status |
| `POST` | `/v1/auth/register` | None | `201` session or `202` email confirmation required |
| `POST` | `/v1/auth/login` | None | `200` Supabase session |
| `POST` | `/v1/parse` | None | `200` complete OCR result; never saved |
| `POST` | `/v1/node-wars` | Optional | Without a token: `200` complete OCR result; not saved |
| `POST` | `/v1/node-wars` | Bearer token | `202` background import job |
| `GET` | `/v1/node-wars` | Bearer token | `200` uploaded Node War summaries |
| `GET` | `/v1/node-wars/jobs/:job_id` | Bearer token | `200` import job status |
| `GET` | `/v1/node-wars/:node_war_id` | Bearer token | `200` saved Node War and player scores |

Both POST routes accept `multipart/form-data`. `/v1/parse` and anonymous
`/v1/node-wars` requests accept exactly one file named `image`. Authenticated
`/v1/node-wars` requests additionally accept repeated fields named `images`.
Supported formats are PNG, JPEG, WebP, BMP, and TIFF.

## Health response

`GET /healthz`

```json
{
  "status": "ok"
}
```

## Username registration

`POST /v1/auth/register` requires `application/json`:

```json
{
  "email": "player@example.com",
  "username": "PlayerOne",
  "password": "password123"
}
```

Usernames contain 3-30 ASCII letters, numbers, or underscores and are unique
case-insensitively. With email confirmation enabled, success returns
`202 Accepted`:

```json
{
  "status": "email_confirmation_required"
}
```

If Supabase immediately confirms the account, success returns `201 Created`
with the session format shown below. An unavailable username returns
`409 Conflict`.

## Username login

`POST /v1/auth/login` requires `application/json`:

```json
{
  "username": "PlayerOne",
  "password": "password123"
}
```

Success returns `200 OK` with `Cache-Control: no-store`:

```json
{
  "access_token": "SUPABASE_ACCESS_TOKEN",
  "refresh_token": "SUPABASE_REFRESH_TOKEN",
  "token_type": "bearer",
  "expires_in": 3600
}
```

Both an unknown username and an incorrect password return `401 Unauthorized`
with the same response:

```json
{
  "error": "invalid username or password"
}
```

Repeated login or registration attempts can return `429 Too Many Requests`.
Send the returned access token to protected Node War endpoints as a bearer
token.

## Parse-only response

The following cases return the complete OCR result with `200 OK`:

- `POST /v1/parse`
- `POST /v1/node-wars` without an `Authorization` header

Numeric and duration values inside `rows` are OCR strings in this response.
They have not been converted to database types. An empty value is represented
as an empty string.

```json
{
  "source": "scoreboard.png",
  "date": "2026-08-10",
  "result": "WIN",
  "raw_date_text": "2026-8-10 Victory",
  "parser_version": "1.2.0",
  "anchor": {
    "text": "Node War Result",
    "confidence": 0.9999,
    "box": [570, 45, 868, 83]
  },
  "table_box": [0, 151, 1459, 764],
  "image": {
    "width": 1459,
    "height": 764
  },
  "warnings": [],
  "columns": [
    "class",
    "enemy_kill",
    "death",
    "max_kill_streak",
    "damage_dealt",
    "damage_taken",
    "cc_hits",
    "hp_healed",
    "ally_hp_healed",
    "total_damage_to_fort",
    "cannon_hits",
    "objects_destroyed_by_cannon",
    "max_cannon_hit_distance",
    "traps_triggered",
    "time_dead",
    "time_survived"
  ],
  "rows": [
    {
      "family_name": "นักรบไทย",
      "class": "Warrior Succession",
      "enemy_kill": "4",
      "death": "2",
      "max_kill_streak": "3",
      "damage_dealt": "1.5M",
      "damage_taken": "95275",
      "cc_hits": "21",
      "hp_healed": "55388",
      "ally_hp_healed": "3938",
      "total_damage_to_fort": "43004",
      "cannon_hits": "0",
      "objects_destroyed_by_cannon": "0",
      "max_cannon_hit_distance": "0",
      "traps_triggered": "1",
      "time_dead": "00:49",
      "time_survived": "23:11",
      "y": 217
    }
  ],
  "class_recognition": {
    "matched": 1,
    "ambiguous": 0
  },
  "family_recognition": {
    "verified": 1,
    "corrected": 0,
    "ambiguous": 0
  }
}
```

### Parse-only fields

| Field | Type | Meaning |
| --- | --- | --- |
| `source` | string | Sanitized uploaded filename used during OCR |
| `date` | string | Node War date as `YYYY-MM-DD`, or `""` when undetected |
| `result` | string | `WIN`, `LOSE`, or `""` when undetected |
| `raw_date_text` | string | Unmodified OCR text used to derive date and result |
| `parser_version` | string | Version of the Python response format/parser |
| `anchor` | object | Detected `NODE WAR RESULT` text, confidence, and box |
| `table_box` | four integers | Table coordinates as `[left, top, right, bottom]` |
| `image` | object | Source image width and height in pixels |
| `warnings` | string array | Conditions that may require manual review |
| `columns` | string array | Ordered scoreboard columns detected by the parser |
| `rows` | object array | One parsed object for each player |
| `class_recognition` | object, optional | Number of matched and ambiguous class icons |
| `family_recognition` | object, optional | Number of verified, corrected, and ambiguous names |

Possible warnings are:

- `date_not_detected`
- `result_not_detected`
- `ambiguous_class_icons`
- `ambiguous_family_names`

Thai and Latin family names are returned as normal JSON Unicode strings. JSON
clients should decode the response as UTF-8.

## Authenticated asynchronous import

`POST /v1/node-wars` with a valid `Authorization: Bearer <access-token>` header
returns `202 Accepted` after the image has been staged and the background job
has been created. OCR and database work continue after this response.

The existing singular field remains supported:

```sh
curl -X POST \
  -H "Authorization: Bearer USER_ACCESS_TOKEN" \
  -F "image=@/path/to/scoreboard.png" \
  http://localhost:3000/v1/node-wars
```

```json
{
  "job_id": "6dff6581-a350-48d8-9222-7e63a959991b",
  "status": "queued",
  "status_url": "/v1/node-wars/jobs/6dff6581-a350-48d8-9222-7e63a959991b",
  "submitted_at": "2026-08-11T10:00:00Z"
}
```

### Authenticated batch response

Send multiple `images` fields to create one independent job per image:

```sh
curl -X POST \
  -H "Authorization: Bearer USER_ACCESS_TOKEN" \
  -F "images=@/path/to/scoreboard-1.png" \
  -F "images=@/path/to/scoreboard-2.png" \
  http://localhost:3000/v1/node-wars
```

```json
{
  "jobs": [
    {
      "job_id": "6dff6581-a350-48d8-9222-7e63a959991b",
      "status": "queued",
      "status_url": "/v1/node-wars/jobs/6dff6581-a350-48d8-9222-7e63a959991b",
      "submitted_at": "2026-08-12T10:00:00Z"
    },
    {
      "job_id": "2eb78a25-56ca-419e-9c25-fc75044b7757",
      "status": "queued",
      "status_url": "/v1/node-wars/jobs/2eb78a25-56ca-419e-9c25-fc75044b7757",
      "submitted_at": "2026-08-12T10:00:00Z"
    }
  ],
  "count": 2
}
```

Batch upload is authenticated-only and is limited by `MAX_BATCH_IMAGES`, which
defaults to 10. `MAX_UPLOAD_MB` still limits every individual image, and the
combined multipart request must fit within approximately the same configured
payload limit. If any image fails upload validation, no jobs from that request
are queued.

The frontend should poll `status_url` with the same bearer token. Job state is
scoped to the authenticated user.

### Job status response

`GET /v1/node-wars/jobs/:job_id`

The possible states are `queued`, `processing`, `completed`, and `failed`.

Completed example:

```json
{
  "job_id": "6dff6581-a350-48d8-9222-7e63a959991b",
  "status": "completed",
  "submitted_at": "2026-08-11T10:00:00Z",
  "started_at": "2026-08-11T10:00:00.015Z",
  "finished_at": "2026-08-11T10:02:11.482Z",
  "result": {
    "id": "6919c173-727d-41cc-9510-7532b63c9a82",
    "war_date": "2026-08-10",
    "result": "WIN",
    "needs_review": false,
    "player_count": 15
  }
}
```

Failed example:

```json
{
  "job_id": "6dff6581-a350-48d8-9222-7e63a959991b",
  "status": "failed",
  "submitted_at": "2026-08-11T10:00:00Z",
  "started_at": "2026-08-11T10:00:00.015Z",
  "finished_at": "2026-08-11T10:02:11.482Z",
  "error": {
    "code": "unprocessable_scoreboard",
    "message": "the uploaded image could not be parsed as a Node War scoreboard"
  }
}
```

Possible background error codes are:

| Code | Meaning |
| --- | --- |
| `ocr_timeout` | OCR exceeded `OCR_TIMEOUT` |
| `unprocessable_scoreboard` | The image is not a readable Node War scoreboard |
| `invalid_ocr_result` | OCR finished but returned values that cannot be normalized |
| `import_failed` | The parsed scoreboard could not be saved |

Jobs are stored in memory for `IMPORT_JOB_RETENTION`, which defaults to `24h`.
They do not survive an application restart. Successfully committed score data
does survive because it is stored in PostgreSQL.

## Uploaded Node Wars response

`GET /v1/node-wars` returns every Node War owned by the authenticated account.
It returns lightweight summaries rather than every player score. Results are
ordered by newest war date first, with undetected dates last.

```json
{
  "node_wars": [
    {
      "id": "6919c173-727d-41cc-9510-7532b63c9a82",
      "war_date": "2026-08-10",
      "result": "WIN",
      "source_file": "scoreboard.png",
      "needs_review": false,
      "player_count": 15,
      "created_at": "2026-08-11T10:02:11.450Z"
    },
    {
      "id": "35a798e2-3781-42f5-84c5-a0c2d62cd19e",
      "war_date": null,
      "result": null,
      "source_file": "unclear-scoreboard.png",
      "needs_review": true,
      "player_count": 12,
      "created_at": "2026-08-09T12:20:00Z",
      "warnings": [
        "date_not_detected",
        "result_not_detected"
      ]
    }
  ],
  "count": 2
}
```

An account with no saved Node Wars receives:

```json
{
  "node_wars": [],
  "count": 0
}
```

## Saved score response

After a job is `completed`, use `result.id` with:

`GET /v1/node-wars/:node_war_id`

```json
{
  "id": "6919c173-727d-41cc-9510-7532b63c9a82",
  "war_date": "2026-08-10",
  "result": "WIN",
  "source_file": "scoreboard.png",
  "raw_date_text": "2026-8-10 Victory",
  "needs_review": false,
  "ocr_metadata": {
    "schema_version": 1,
    "parser_version": "1.2.0",
    "image": {
      "width": 1459,
      "height": 764
    },
    "class_recognition": {
      "matched": 15,
      "ambiguous": 0
    },
    "family_recognition": {
      "verified": 15,
      "corrected": 0,
      "ambiguous": 0
    }
  },
  "created_at": "2026-08-11T10:02:11.450Z",
  "players": [
    {
      "id": "a9cfe583-b260-4888-aaf5-69b46bac3822",
      "family_name": "นักรบไทย",
      "class": "Warrior Succession",
      "enemy_kill": 4,
      "death": 2,
      "max_kill_streak": 3,
      "damage_dealt": 1500000,
      "damage_taken": 95275,
      "cc_hits": 21,
      "hp_healed": 55388,
      "ally_hp_healed": 3938,
      "total_damage_to_fort": 43004,
      "cannon_hits": 0,
      "objects_destroyed_by_cannon": 0,
      "max_cannon_hit_distance": 0,
      "traps_triggered": 1,
      "time_dead_seconds": 49,
      "time_survived_seconds": 1391,
      "source_y": 217,
      "created_at": "2026-08-11T10:02:11.460Z"
    }
  ]
}
```

Unlike the parse-only response, saved numeric fields are JSON numbers and
durations are integer seconds. Any nullable database value is returned as
`null`. Players are ordered by their original vertical `source_y` position.
The API returns `404` for both a missing Node War and one owned by another user,
so record existence is not leaked across accounts.

## Error responses

Every handled HTTP error uses the same shape:

```json
{
  "error": "human-readable error message"
}
```

| Status | Situation | Error message |
| --- | --- | --- |
| `400 Bad Request` | Registration fields are invalid | `invalid registration request` |
| `400 Bad Request` | Supabase rejects registration | `registration could not be completed` |
| `400 Bad Request` | Missing multipart `image` field | `multipart form field \"image\" is required` |
| `400 Bad Request` | Missing authenticated upload fields | `multipart form field \"images\" is required` |
| `400 Bad Request` | Batch contains too many images | `no more than <N> images may be uploaded at once` |
| `401 Unauthorized` | Username is unknown or password is incorrect | `invalid username or password` |
| `401 Unauthorized` | Malformed bearer header | `a valid bearer access token is required` |
| `401 Unauthorized` | Invalid or expired token | `the access token is invalid or expired` |
| `409 Conflict` | Username is already used | `username is unavailable` |
| `413 Content Too Large` | Image exceeds configured limit | `image exceeds the <N> MB upload limit` |
| `415 Unsupported Media Type` | Auth request is not JSON | `content type must be application/json` |
| `415 Unsupported Media Type` | Unsupported or empty image | `image must be PNG, JPEG, WebP, BMP, or TIFF` |
| `429 Too Many Requests` | Login or registration rate limit reached | `too many login attempts` or `too many registration attempts` |
| `404 Not Found` | Job is missing, expired, or owned by another user | `import job not found` |
| `404 Not Found` | Node War is missing or owned by another user | `node war not found` |
| `422 Unprocessable Entity` | Synchronous parse-only OCR cannot parse the image | `the uploaded image could not be parsed as a Node War scoreboard` |
| `500 Internal Server Error` | Upload cannot be staged | `could not save uploaded image` |
| `500 Internal Server Error` | OCR output cannot be read | `could not read the OCR result` |
| `500 Internal Server Error` | Uploaded Node War list query fails | `could not list node wars` |
| `500 Internal Server Error` | Saved score query fails | `could not read node war scores` |
| `503 Service Unavailable` | Supabase Auth cannot be reached | `authentication service is unavailable` |
| `504 Gateway Timeout` | Synchronous parse-only OCR exceeds `OCR_TIMEOUT` | `scoreboard OCR timed out` |

Detailed internal errors are logged with the matching `X-Request-ID`; stack
traces, credentials, database details, and filesystem paths are not returned to
the client. Once an authenticated upload has returned `202`, OCR and database
failures are reported by the job resource rather than as later HTTP errors on
the original POST request.
