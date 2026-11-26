package runner

import (
	"context"
	"crypto/tls"
	"html"
	"io"
	"mime"
	"net/http"
	"strings"
	"sync"
	"time"

	"mytool/internal/parser"
)

const maxTitleScanBytes = 256 * 1024

// Options configures request execution.
type Options struct {
	Workers         int
	Timeout         time.Duration
	FollowRedirects bool
	InsecureTLS     bool
	Client          *http.Client
}

// Result holds the outcome of executing one request case.
type Result struct {
	Case       parser.Case
	StatusCode int
	Size       int64
	Title      string
	Duration   time.Duration
	Err        error
}

// Run executes all cases concurrently and returns results in input order.
func Run(ctx context.Context, cases []parser.Case, opts Options) []Result {
	if len(cases) == 0 {
		return nil
	}

	workers := opts.Workers
	if workers < 1 {
		workers = 1
	}
	if workers > len(cases) {
		workers = len(cases)
	}

	client := opts.Client
	if client == nil {
		client = newHTTPClient(workers, opts.FollowRedirects, opts.InsecureTLS)
	}

	results := make([]Result, len(cases))
	jobs := make(chan int, len(cases))
	for i := range cases {
		jobs <- i
	}
	close(jobs)

	var wg sync.WaitGroup
	for range workers {
		wg.Go(func() {
			for idx := range jobs {
				if err := ctx.Err(); err != nil {
					results[idx] = Result{Case: cases[idx], Err: err}
					continue
				}
				results[idx] = executeOne(ctx, client, cases[idx], opts.Timeout)
			}
		})
	}
	wg.Wait()

	return results
}

func newHTTPClient(workers int, followRedirects, insecureTLS bool) *http.Client {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.MaxIdleConnsPerHost = workers
	if insecureTLS {
		if transport.TLSClientConfig == nil {
			transport.TLSClientConfig = &tls.Config{}
		}
		transport.TLSClientConfig.InsecureSkipVerify = true
	}

	client := &http.Client{
		Transport: transport,
	}
	if !followRedirects {
		client.CheckRedirect = func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		}
	}
	return client
}

func executeOne(ctx context.Context, client *http.Client, c parser.Case, timeout time.Duration) Result {
	start := time.Now()

	reqCtx := ctx
	var cancel context.CancelFunc
	if timeout > 0 {
		reqCtx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}

	req, err := http.NewRequestWithContext(reqCtx, c.Method, c.URL, nil)
	if err != nil {
		return Result{
			Case:     c,
			Duration: time.Since(start),
			Err:      err,
		}
	}

	for _, h := range c.Headers {
		if strings.EqualFold(h.Key, "Host") {
			req.Host = h.Value
			continue
		}
		req.Header.Add(h.Key, h.Value)
	}

	resp, err := client.Do(req)
	if err != nil {
		return Result{
			Case:     c,
			Duration: time.Since(start),
			Err:      err,
		}
	}
	defer resp.Body.Close()

	var (
		size    int64
		title   string
		readErr error
	)

	if shouldExtractTitle(resp.Header.Get("Content-Type")) {
		head, err := io.ReadAll(io.LimitReader(resp.Body, maxTitleScanBytes))
		size = int64(len(head))
		readErr = err
		if readErr == nil {
			var rest int64
			rest, readErr = io.Copy(io.Discard, resp.Body)
			size += rest
		}
		if len(head) > 0 {
			title = extractTitle(head)
		}
	} else {
		size, readErr = io.Copy(io.Discard, resp.Body)
	}

	return Result{
		Case:       c,
		StatusCode: resp.StatusCode,
		Size:       size,
		Title:      title,
		Duration:   time.Since(start),
		Err:        readErr,
	}
}

func shouldExtractTitle(contentType string) bool {
	ct := strings.TrimSpace(contentType)
	if ct == "" {
		return true
	}

	mediaType, _, err := mime.ParseMediaType(ct)
	if err != nil {
		return strings.Contains(strings.ToLower(ct), "html")
	}

	switch strings.ToLower(mediaType) {
	case "text/html", "application/xhtml+xml", "text/xml", "application/xml":
		return true
	default:
		return false
	}
}

func extractTitle(body []byte) string {
	s := string(body)
	for i := 0; i < len(s); {
		lt := strings.IndexByte(s[i:], '<')
		if lt < 0 {
			return ""
		}
		i += lt

		switch {
		case strings.HasPrefix(s[i:], "<!--"):
			end := strings.Index(s[i+4:], "-->")
			if end < 0 {
				return ""
			}
			i += 4 + end + 3

		case hasTagPrefix(s[i:], "script"):
			end := indexClosingTagEnd(s[i+7:], "script")
			if end < 0 {
				return ""
			}
			i += 7 + end

		case hasTagPrefix(s[i:], "style"):
			end := indexClosingTagEnd(s[i+6:], "style")
			if end < 0 {
				return ""
			}
			i += 6 + end

		case hasTagPrefix(s[i:], "title"):
			gt := strings.IndexByte(s[i+6:], '>')
			if gt < 0 {
				return ""
			}
			tagEnd := i + 6 + gt
			if strings.HasSuffix(strings.TrimSpace(s[i+6:tagEnd]), "/") {
				i = tagEnd + 1
				continue
			}
			contentStart := tagEnd + 1
			closeStart := indexClosingTagStart(s[contentStart:], "title")
			if closeStart < 0 {
				return ""
			}
			return cleanTitle(s[contentStart : contentStart+closeStart])

		default:
			i++
		}
	}
	return ""
}

func hasTagPrefix(s, tag string) bool {
	if len(s) < 1+len(tag)+1 || s[0] != '<' {
		return false
	}
	if !equalFoldASCII(s[1:1+len(tag)], tag) {
		return false
	}
	return isTagDelimiter(s[1+len(tag)])
}

func indexClosingTagStart(s, tag string) int {
	for i := 0; i < len(s); {
		lt := strings.IndexByte(s[i:], '<')
		if lt < 0 {
			return -1
		}
		pos := i + lt
		if isClosingTagAt(s[pos:], tag) >= 0 {
			return pos
		}
		i = pos + 1
	}
	return -1
}

func indexClosingTagEnd(s, tag string) int {
	for i := 0; i < len(s); {
		lt := strings.IndexByte(s[i:], '<')
		if lt < 0 {
			return -1
		}
		pos := i + lt
		if end := isClosingTagAt(s[pos:], tag); end >= 0 {
			return pos + end
		}
		i = pos + 1
	}
	return -1
}

func isClosingTagAt(s, tag string) int {
	prefixLen := 2 + len(tag)
	if len(s) < prefixLen+1 || s[0] != '<' || s[1] != '/' {
		return -1
	}
	if !equalFoldASCII(s[2:prefixLen], tag) {
		return -1
	}
	j := prefixLen
	for j < len(s) && isASCIIWhitespace(s[j]) {
		j++
	}
	if j < len(s) && s[j] == '>' {
		return j + 1
	}
	return -1
}

func equalFoldASCII(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := 0; i < len(a); i++ {
		ca, cb := a[i], b[i]
		if ca >= 'A' && ca <= 'Z' {
			ca += 'a' - 'A'
		}
		if cb >= 'A' && cb <= 'Z' {
			cb += 'a' - 'A'
		}
		if ca != cb {
			return false
		}
	}
	return true
}

func isTagDelimiter(c byte) bool {
	return c == '>' || c == '/' || isASCIIWhitespace(c)
}

func isASCIIWhitespace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f'
}

func cleanTitle(raw string) string {
	unescaped := html.UnescapeString(raw)
	var b strings.Builder
	b.Grow(len(unescaped))
	for _, r := range unescaped {
		switch {
		case r == '\t' || r == '\n' || r == '\r' || r == '\f':
			b.WriteByte(' ')
		case r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f):
			continue
		default:
			b.WriteRune(r)
		}
	}
	return strings.Join(strings.Fields(b.String()), " ")
}
