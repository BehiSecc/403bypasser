package runner

import (
	"context"
	"crypto/tls"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"mytool/internal/parser"
)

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

	size, readErr := io.Copy(io.Discard, resp.Body)
	return Result{
		Case:       c,
		StatusCode: resp.StatusCode,
		Size:       size,
		Duration:   time.Since(start),
		Err:        readErr,
	}
}
