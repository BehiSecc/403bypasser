# 403bypasser

Sends HTTP request variants defined in a cases file against a base URL and path, calibrates against a live baseline, and prints only the responses that differ (status, size, title, headers, or body).

## Quick start

```bash
go build -o 403bypasser ./cmd/403bypasser
./403bypasser https://example.com /api
```

## How diffing works

Before running `cases.txt`, `403bypasser` probes `GET {base}/{path}` twice to detect dynamic body jitter and probes a random sibling path to fingerprint generic or soft-404 responses.

- Prints the `BASELINE` line first, then only cases that differ from it (plus any request errors) across status, size, title, redirect target, content type, word count, or body hash.
- Collapses cases that match the baseline or the not-found fingerprint into a summary count at the bottom.
- Falls back to printing all results if the baseline probe fails.

## Cases format

Each non-empty line in `cases.txt` defines one request (lines starting with `#` are ignored):

```text
{base}/{path}
{base}/{path}test
{base}/{path} -H "Myheader: value"
{base}/{path} -H "X-One: 1" -H "X-Two: 2" | POST
{base}/{path} | OPTIONS
```

- `{base}` expands to the base URL without trailing slashes.
- `{path}` expands to the target path without leading slashes.
- `-H "Name: Value"` (or `--header`) adds a request header and can be repeated. Placeholders also expand inside header values.
- `| METHOD` sets the HTTP method (defaults to `GET`).

## Flags

- `-c` Path to cases file (default `cases.txt`)
- `-w` Concurrent workers (default `10`)
- `-t` Per-request timeout (default `10s`)
- `-follow` Follow HTTP redirects (default `false`)
- `-k` Skip TLS certificate verification (default `false`)
- `-no-color` Disable ANSI colors
- `-u`, `-p` Optional flags for base URL and path instead of positional arguments

## Project structure

```text
.
├── cmd/403bypasser/   CLI entrypoint
├── internal/
│   ├── parser/        Cases file lexer and template expansion
│   ├── runner/        Concurrent HTTP execution and baseline calibration
│   ├── diff/          Baseline comparison and not-found filtering
│   └── output/        Aligned terminal report formatter
└── cases.txt          Default request cases
```
