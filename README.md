# 403bypasser

Sends HTTP request variants against a base URL and path, calibrates against a live baseline, and prints only the responses that differ (status, size, title, redirect target, headers, or body).

## Install

```bash
go install github.com/BehiSecc/403bypasser/cmd/403bypasser@latest
```

Or build from source:

```bash
go build -o 403bypasser ./cmd/403bypasser
```

## Quick start

```bash
403bypasser https://example.com /api
403bypasser -H "Cookie: session=abc" https://example.com /admin
```

Only test targets you are authorized to scan. The built-in `cases.txt` includes state-changing HTTP methods (`POST`, `PUT`, `PATCH`, `DELETE`, WebDAV); pass a custom `-c` file if you need strictly read-only probes.

## How diffing works

Before running cases, `403bypasser` probes `GET {base}/{path}` twice to detect dynamic body jitter and probes a random sibling path to fingerprint generic or soft-404 responses.

- Prints the `BASELINE` line first, then only cases that differ from it (plus any request errors) across status, size, title, redirect target, content type, word count, or body hash.
- Displays redirect destinations inline (`-> target`) and appends a diff note when only non-column attributes (content type, word count, body hash, or missing redirect) changed.
- Collapses cases that match the baseline or the not-found fingerprint into a summary count at the bottom.
- Falls back to printing all results if the baseline probe fails.

## Cases format

`cases.txt` is embedded into the binary by default. Pass `-c path/to/cases.txt` to use a custom file.

Each non-empty line defines one request (lines starting with `#` are ignored):

```text
{base}/{path}
{base}/{path}test
{base}/{path} -H "Myheader: value"
{base}/{path} -H "X-One: 1" -H "X-Two: 2" | POST
{base}/{path} | OPTIONS
```

- `{base}` expands to the base URL without trailing slashes.
- `{path}` expands to the target path without leading slashes (`{Path}` flips the first letter of the last segment, `{PATH}` uppercases the path, `{path_hex}` and `{path_hex2}` single- or double-percent-encode its first byte).
- `-H "Name: Value"` (or `--header`) adds a request header and can be repeated. Placeholders also expand inside header values.
- `| METHOD` sets the HTTP method (defaults to `GET`).

## Flags

- `-c` Path to custom cases file (default: built-in `cases.txt`)
- `-H` Extra request header `"Name: Value"` sent on calibration and all cases (repeatable; overridden by matching per-case headers)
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
├── cases.go           Embedded default cases loader
├── cases.txt          Default request cases
└── LICENSE            MIT license
```
