package parser

import (
	"bufio"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
)

// Header represents a single HTTP request header.
type Header struct {
	Key   string
	Value string
}

// Case represents one parsed request entry from a cases file.
type Case struct {
	Line    int
	Raw     string
	Method  string
	URL     string
	Headers []Header
}

type token struct {
	val    string
	isPipe bool
}

// NormalizeBase validates the base URL and removes trailing slashes.
func NormalizeBase(rawBase string) (string, error) {
	base := strings.TrimSpace(rawBase)
	if base == "" {
		return "", fmt.Errorf("base URL is required")
	}

	u, err := url.Parse(base)
	if err != nil {
		return "", fmt.Errorf("invalid base URL %q: %w", rawBase, err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return "", fmt.Errorf("invalid base URL %q: scheme must be http or https", rawBase)
	}
	if u.Host == "" {
		return "", fmt.Errorf("invalid base URL %q: host is required", rawBase)
	}

	return strings.TrimRight(base, "/"), nil
}

// NormalizePath removes leading slashes so "{base}/{path}" does not double-slash.
func NormalizePath(rawPath string) string {
	return strings.TrimLeft(strings.TrimSpace(rawPath), "/")
}

// ParseFile reads and parses request cases from a file path.
func ParseFile(filename, rawBase, rawPath string) ([]Case, error) {
	f, err := os.Open(filename)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	return Parse(f, rawBase, rawPath)
}

// Parse reads and parses request cases line by line from r.
func Parse(r io.Reader, rawBase, rawPath string) ([]Case, error) {
	base, err := NormalizeBase(rawBase)
	if err != nil {
		return nil, err
	}
	path := NormalizePath(rawPath)
	replacer := newPathReplacer(base, path)

	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)

	var cases []Case
	lineNum := 0
	for scanner.Scan() {
		lineNum++
		raw := strings.TrimSpace(scanner.Text())
		if raw == "" || strings.HasPrefix(raw, "#") {
			continue
		}

		c, err := parseLine(lineNum, raw, replacer)
		if err != nil {
			return nil, fmt.Errorf("line %d: %w", lineNum, err)
		}
		cases = append(cases, c)
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("reading cases: %w", err)
	}

	return cases, nil
}

func parseLine(lineNum int, raw string, replacer *strings.Replacer) (Case, error) {
	tokens, err := tokenize(raw)
	if err != nil {
		return Case{}, err
	}
	if len(tokens) == 0 {
		return Case{}, fmt.Errorf("empty case")
	}

	first := tokens[0]
	if first.isPipe || first.val == "-H" || first.val == "--header" {
		return Case{}, fmt.Errorf("case must start with a URL template")
	}

	c := Case{
		Line:   lineNum,
		Raw:    raw,
		Method: http.MethodGet,
		URL:    replacer.Replace(first.val),
	}

	methodSet := false
	for i := 1; i < len(tokens); i++ {
		tok := tokens[i]

		switch {
		case tok.isPipe:
			if methodSet {
				return Case{}, fmt.Errorf("duplicate HTTP method specifier")
			}
			if i+1 >= len(tokens) || tokens[i+1].isPipe {
				return Case{}, fmt.Errorf("missing HTTP method after '|'")
			}
			i++
			method := strings.ToUpper(strings.TrimSpace(tokens[i].val))
			if !isValidMethod(method) {
				return Case{}, fmt.Errorf("invalid HTTP method %q", tokens[i].val)
			}
			c.Method = method
			methodSet = true

		case tok.val == "-H" || tok.val == "--header":
			if i+1 >= len(tokens) || tokens[i+1].isPipe {
				return Case{}, fmt.Errorf("missing header value after %s", tok.val)
			}
			i++
			h, err := ParseHeader(replacer.Replace(tokens[i].val))
			if err != nil {
				return Case{}, err
			}
			c.Headers = append(c.Headers, h)

		case strings.HasPrefix(tok.val, "-H") && len(tok.val) > 2:
			h, err := ParseHeader(replacer.Replace(tok.val[2:]))
			if err != nil {
				return Case{}, err
			}
			c.Headers = append(c.Headers, h)

		case strings.HasPrefix(tok.val, "--header="):
			h, err := ParseHeader(replacer.Replace(strings.TrimPrefix(tok.val, "--header=")))
			if err != nil {
				return Case{}, err
			}
			c.Headers = append(c.Headers, h)

		default:
			return Case{}, fmt.Errorf("unexpected token %q", tok.val)
		}
	}

	return c, nil
}

// ParseHeader parses a single "Name: Value" header string.
func ParseHeader(raw string) (Header, error) {
	key, val, ok := strings.Cut(raw, ":")
	if !ok {
		return Header{}, fmt.Errorf("invalid header %q (expected \"Name: Value\")", raw)
	}
	key = strings.TrimSpace(key)
	if key == "" {
		return Header{}, fmt.Errorf("invalid header %q (empty header name)", raw)
	}
	return Header{
		Key:   key,
		Value: strings.TrimSpace(val),
	}, nil
}

func tokenize(line string) ([]token, error) {
	var (
		tokens   []token
		buf      strings.Builder
		hasToken bool
		inSingle bool
		inDouble bool
	)

	flush := func() {
		if hasToken {
			tokens = append(tokens, token{val: buf.String()})
			buf.Reset()
			hasToken = false
		}
	}

	for i := 0; i < len(line); i++ {
		ch := line[i]

		if inSingle {
			if ch == '\'' {
				inSingle = false
			} else {
				buf.WriteByte(ch)
			}
			continue
		}

		if inDouble {
			if ch == '\\' && i+1 < len(line) && (line[i+1] == '"' || line[i+1] == '\\') {
				i++
				buf.WriteByte(line[i])
			} else if ch == '"' {
				inDouble = false
			} else {
				buf.WriteByte(ch)
			}
			continue
		}

		switch ch {
		case ' ', '\t':
			flush()
		case '|':
			flush()
			tokens = append(tokens, token{val: "|", isPipe: true})
		case '\'':
			inSingle = true
			hasToken = true
		case '"':
			inDouble = true
			hasToken = true
		default:
			buf.WriteByte(ch)
			hasToken = true
		}
	}

	if inSingle || inDouble {
		return nil, fmt.Errorf("unclosed quote")
	}

	flush()
	return tokens, nil
}

// isValidMethod checks RFC 9110 HTTP token characters.
func isValidMethod(m string) bool {
	if m == "" {
		return false
	}
	for i := 0; i < len(m); i++ {
		c := m[i]
		if (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') {
			continue
		}
		switch c {
		case '!', '#', '$', '%', '&', '\'', '*', '+', '-', '.', '^', '_', '`', '|', '~':
			continue
		default:
			return false
		}
	}
	return true
}

func newPathReplacer(base, path string) *strings.Replacer {
	return strings.NewReplacer(
		"{base}", base,
		"{path}", path,
		"{PATH}", upperPathPart(path),
		"{Path}", flipFirstLetter(path),
		"{path_hex}", encodeFirstByte(path, false),
		"{path_hex2}", encodeFirstByte(path, true),
	)
}

func splitPathQuery(path string) (p, suffix string) {
	if i := strings.IndexAny(path, "?#"); i >= 0 {
		return path[:i], path[i:]
	}
	return path, ""
}

func upperPathPart(path string) string {
	p, suffix := splitPathQuery(path)
	return strings.ToUpper(p) + suffix
}

// lastSegmentStart returns the byte index of the first byte in the last non-empty
// path segment before any query/fragment, or -1 if the path has no segment bytes.
func lastSegmentStart(p string) int {
	trimmed := strings.TrimRight(p, "/")
	if trimmed == "" {
		return -1
	}
	if slash := strings.LastIndexByte(trimmed, '/'); slash >= 0 {
		return slash + 1
	}
	return 0
}

func flipFirstLetter(path string) string {
	p, suffix := splitPathQuery(path)
	start := lastSegmentStart(p)
	if start < 0 {
		return path
	}
	end := len(strings.TrimRight(p, "/"))
	for i := start; i < end; i++ {
		c := p[i]
		if c >= 'a' && c <= 'z' {
			return p[:i] + string(c-'a'+'A') + p[i+1:] + suffix
		}
		if c >= 'A' && c <= 'Z' {
			return p[:i] + string(c-'A'+'a') + p[i+1:] + suffix
		}
	}
	return path
}

func encodeFirstByte(path string, double bool) string {
	p, suffix := splitPathQuery(path)
	start := lastSegmentStart(p)
	if start < 0 {
		return path
	}
	var enc string
	if double {
		enc = fmt.Sprintf("%%25%02x", p[start])
	} else {
		enc = fmt.Sprintf("%%%02x", p[start])
	}
	return p[:start] + enc + p[start+1:] + suffix
}
