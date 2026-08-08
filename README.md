# BDO Node War Score Parser API

This GoFiber API accepts one scoreboard screenshot, runs
`node_war_scoreboard_ocr.py`, and returns the script's JSON result.

## Setup

Go 1.24 or newer is recommended for this project. Create a Python virtual
environment and install the OCR dependencies:

```sh
python3 -m venv .venv
.venv/bin/pip install -r requirements.txt
go mod download
```

The Python dependencies may download PaddleOCR models the first time the
endpoint runs.

## Run

```sh
go run ./cmd
```

The service listens on `:3000` by default. Upload a screenshot in the
multipart field named `image`:

```sh
curl -X POST \
  -F "image=@/path/to/scoreboard.png" \
  http://localhost:3000/v1/parse
```

The response is the flattened scoreboard JSON produced by the Python script.
Temporary uploads, CSV files, and annotated images are removed after each
request.

Health check:

```sh
curl http://localhost:3000/healthz
```

## Configuration

| Environment variable | Default | Meaning |
| --- | --- | --- |
| `HTTP_ADDR` | `:3000` | Fiber listen address |
| `PORT` | unset | Port shorthand used when `HTTP_ADDR` is unset |
| `PYTHON_BIN` | `.venv/bin/python`, parent `.venv`, or `python3` | Python executable |
| `OCR_SCRIPT` | `node_war_scoreboard_ocr.py` | OCR script path |
| `CLASS_ICONS_DIR` | `assets/class_icons` | Class templates and manifest |
| `MAX_UPLOAD_MB` | `25` | Maximum uploaded image size |
| `OCR_TIMEOUT` | `10m` | Maximum queue plus OCR time |
| `OCR_CONCURRENCY` | `1` | Maximum simultaneous Python OCR processes |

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
internal/adapters/inbound/httpapi/       Fiber routes and upload handling
internal/adapters/outbound/pythonocr/    Python OCR process adapter
internal/config/                         environment and path configuration
```

Dependencies point toward `internal/core`: the HTTP adapter invokes the
`ScoreboardUseCase` inbound port, and the application service invokes the
`OCREngine` outbound port. `cmd/main.go` creates the concrete adapters and wires
them together.
