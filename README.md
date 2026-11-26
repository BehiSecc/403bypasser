# mytool

Sends HTTP request variants defined in a cases file against a base URL and path, then prints each response's status code, body size in bytes, and HTML page title.

## Quick start

```bash
go build -o mytool ./cmd/mytool
./mytool https://example.com /api
```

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
├── cmd/mytool/        CLI entrypoint
├── internal/
│   ├── parser/        Cases file lexer and template expansion
│   ├── runner/        Concurrent HTTP execution
│   └── output/        Aligned terminal table formatter
└── cases.txt          Default request cases
```
