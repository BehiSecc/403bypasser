package runner

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"fmt"
	"html"
	"io"
	"mime"
	"net/http"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/BehiSecc/403bypasser/internal/parser"
)

const (
	maxTitleScanBytes = 256 * 1024

	// DefaultUserAgent is sent when neither global nor per-case headers specify User-Agent.
	DefaultUserAgent = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"
)

// Options configures request execution.
type Options struct {
	Workers         int
	Timeout         time.Duration
	FollowRedirects bool
	InsecureTLS     bool
	Headers         []parser.Header
	Client          *http.Client
}

// Result holds the outcome and response fingerprint of executing one request case.
type Result struct {
	Case          parser.Case
	StatusCode    int
	Size          int64
	ContentLength int64
	Words         int
	BodyHash      string
	Title         string
	ContentType   string
	Location      string
	FinalURL      string
	Duration      time.Duration
	Err           error
}

// Calibration holds the live reference probes for a target.
type Calibration struct {
	Primary            Result
	Second             Result
	NotFound           Result
	HasSecond          bool
	HasNotFound        bool
	NotFoundPathEchoes int
}

// Runner executes HTTP requests using a shared client and configuration.
type Runner struct {
	opts   Options
	client *http.Client
}

// New creates a Runner with a shared HTTP client.
func New(opts Options) *Runner {
	workers := opts.Workers
	if workers < 1 {
		workers = 1
	}
	opts.Workers = workers
	if len(opts.Headers) > 0 {
		opts.Headers = append([]parser.Header(nil), opts.Headers...)
	}

	client := opts.Client
	if client == nil {
		client = newHTTPClient(workers, opts.FollowRedirects, opts.InsecureTLS)
	}
	return &Runner{opts: opts, client: client}
}

// Run executes all cases concurrently and returns results in input order.
func Run(ctx context.Context, cases []parser.Case, opts Options) []Result {
	return New(opts).Run(ctx, cases)
}

// Run executes all cases concurrently and returns results in input order.
func (r *Runner) Run(ctx context.Context, cases []parser.Case) []Result {
	if len(cases) == 0 {
		return nil
	}

	workers := r.opts.Workers
	if workers > len(cases) {
		workers = len(cases)
	}

	results := make([]Result, len(cases))
	jobs := make(chan int, len(cases))
	for i := range cases {
		jobs <- i
	}
	close(jobs)

	var wg sync.WaitGroup
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for idx := range jobs {
				if err := ctx.Err(); err != nil {
					results[idx] = Result{Case: cases[idx], Err: err}
					continue
				}
				results[idx] = r.executeOne(ctx, cases[idx], "")
			}
		}()
	}
	wg.Wait()

	return results
}

// Calibrate probes the plain target twice (to detect dynamic bodies/jitter) and a
// random nonexistent sibling path (to detect generic or soft-404 responses).
func (r *Runner) Calibrate(ctx context.Context, rawBase, rawPath string) (Calibration, error) {
	base, err := parser.NormalizeBase(rawBase)
	if err != nil {
		return Calibration{}, err
	}
	path := parser.NormalizePath(rawPath)

	baseURL := base + "/" + path
	baseCase := parser.Case{
		Method: http.MethodGet,
		URL:    baseURL,
		Raw:    "{base}/{path}",
	}

	primary := r.executeOne(ctx, baseCase, "")
	cal := Calibration{Primary: primary}
	if primary.Err != nil {
		return cal, nil
	}

	nfToken, nfURL := buildNotFoundURL(base, path)
	notFoundCase := parser.Case{
		Method: http.MethodGet,
		URL:    nfURL,
		Raw:    "not-found-probe",
	}

	var wg sync.WaitGroup
	var second, notFound Result
	var nfEchoes int
	wg.Add(2)
	go func() {
		defer wg.Done()
		second = r.executeOne(ctx, baseCase, "")
	}()
	go func() {
		defer wg.Done()
		notFound, nfEchoes = r.executeWithEchoCount(ctx, notFoundCase, nfToken)
	}()
	wg.Wait()

	if second.Err == nil {
		cal.Second = second
		cal.HasSecond = true
	}
	if notFound.Err == nil {
		cal.NotFound = notFound
		cal.HasNotFound = true
		cal.NotFoundPathEchoes = nfEchoes
	}

	return cal, nil
}

func buildNotFoundURL(base, path string) (token, rawURL string) {
	token = randomHex(8)
	cleanPath, _, _ := strings.Cut(path, "?")
	cleanPath = strings.TrimRight(cleanPath, "/")
	if cleanPath == "" {
		return token, fmt.Sprintf("%s/%s", base, token)
	}
	return token, fmt.Sprintf("%s/%s-%s", base, cleanPath, token)
}

func randomHex(nBytes int) string {
	b := make([]byte, nBytes)
	if _, err := rand.Read(b); err != nil {
		return fmt.Sprintf("%x", time.Now().UnixNano())
	}
	return hex.EncodeToString(b)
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

func (r *Runner) executeOne(ctx context.Context, c parser.Case, echoToken string) Result {
	res, _ := r.executeWithEchoCount(ctx, c, echoToken)
	return res
}

func (r *Runner) executeWithEchoCount(ctx context.Context, c parser.Case, echoToken string) (Result, int) {
	start := time.Now()

	reqCtx := ctx
	var cancel context.CancelFunc
	if r.opts.Timeout > 0 {
		reqCtx, cancel = context.WithTimeout(ctx, r.opts.Timeout)
		defer cancel()
	}

	req, err := http.NewRequestWithContext(reqCtx, c.Method, c.URL, nil)
	if err != nil {
		return Result{
			Case:     c,
			Duration: time.Since(start),
			Err:      err,
		}, 0
	}

	overridden := make(map[string]bool, len(c.Headers))
	hasUserAgent := false
	for _, h := range c.Headers {
		key := strings.ToLower(h.Key)
		overridden[key] = true
		if key == "user-agent" {
			hasUserAgent = true
		}
	}

	for _, h := range r.opts.Headers {
		key := strings.ToLower(h.Key)
		if overridden[key] {
			continue
		}
		if key == "user-agent" {
			hasUserAgent = true
		}
		if key == "host" {
			req.Host = h.Value
			continue
		}
		req.Header.Add(h.Key, h.Value)
	}

	for _, h := range c.Headers {
		if strings.EqualFold(h.Key, "Host") {
			req.Host = h.Value
			continue
		}
		req.Header.Add(h.Key, h.Value)
	}

	if !hasUserAgent {
		req.Header.Set("User-Agent", DefaultUserAgent)
	}

	resp, err := r.client.Do(req)
	if err != nil {
		return Result{
			Case:     c,
			Duration: time.Since(start),
			Err:      err,
		}, 0
	}
	defer resp.Body.Close()

	rawCT := resp.Header.Get("Content-Type")
	wantTitle := shouldExtractTitle(rawCT)
	hasher := sha256.New()
	var words wordCounter
	writers := []io.Writer{hasher, &words}

	var head *limitedWriter
	if wantTitle || echoToken != "" {
		head = &limitedWriter{limit: maxTitleScanBytes}
		writers = append(writers, head)
	}

	size, readErr := io.Copy(io.MultiWriter(writers...), resp.Body)

	var title string
	var echoCount int
	if head != nil && head.buf.Len() > 0 {
		captured := head.buf.Bytes()
		if wantTitle {
			title = extractTitle(captured)
		}
		if echoToken != "" {
			echoCount = bytes.Count(captured, []byte(echoToken))
		}
	}

	var finalURL string
	if resp.Request != nil && resp.Request.URL != nil {
		if u := resp.Request.URL.String(); u != c.URL {
			finalURL = sanitizeHeaderValue(u)
		}
	}

	return Result{
		Case:          c,
		StatusCode:    resp.StatusCode,
		Size:          size,
		ContentLength: resp.ContentLength,
		Words:         words.count,
		BodyHash:      hex.EncodeToString(hasher.Sum(nil)),
		Title:         title,
		ContentType:   normalizeMediaType(rawCT),
		Location:      sanitizeHeaderValue(resp.Header.Get("Location")),
		FinalURL:      finalURL,
		Duration:      time.Since(start),
		Err:           readErr,
	}, echoCount
}

type limitedWriter struct {
	buf   bytes.Buffer
	limit int
}

func (w *limitedWriter) Write(p []byte) (int, error) {
	rem := w.limit - w.buf.Len()
	if rem > 0 {
		if len(p) <= rem {
			w.buf.Write(p)
		} else {
			w.buf.Write(p[:rem])
		}
	}
	return len(p), nil
}

type wordCounter struct {
	count  int
	inWord bool
}

func (w *wordCounter) Write(p []byte) (int, error) {
	for _, b := range p {
		if isWordSpace(b) {
			w.inWord = false
		} else if !w.inWord {
			w.inWord = true
			w.count++
		}
	}
	return len(p), nil
}

func isWordSpace(b byte) bool {
	return b == ' ' || b == '\t' || b == '\n' || b == '\r' || b == '\f' || b == '\v'
}

func normalizeMediaType(raw string) string {
	ct := strings.TrimSpace(raw)
	if ct == "" {
		return ""
	}
	mediaType, _, err := mime.ParseMediaType(ct)
	if err != nil {
		base, _, _ := strings.Cut(ct, ";")
		return sanitizeHeaderValue(strings.ToLower(strings.TrimSpace(base)))
	}
	return strings.ToLower(mediaType)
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
	return collapseSafeText(html.UnescapeString(raw))
}

func sanitizeHeaderValue(raw string) string {
	return collapseSafeText(raw)
}

func collapseSafeText(raw string) string {
	var b strings.Builder
	b.Grow(len(raw))
	for _, r := range raw {
		switch {
		case unicode.IsSpace(r):
			b.WriteByte(' ')
		case r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f):
			continue
		default:
			b.WriteRune(r)
		}
	}
	return strings.Join(strings.Fields(b.String()), " ")
}
