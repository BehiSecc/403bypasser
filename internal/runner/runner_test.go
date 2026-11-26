package runner

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"403bypasser/internal/parser"
)

func TestRunExecutesCasesAndPreservesOrder(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/items":
			if r.Header.Get("Myheader") == "value" {
				w.Header().Set("Content-Type", "text/html; charset=utf-8")
				w.WriteHeader(http.StatusAccepted)
				_, _ = w.Write([]byte("<html><head><title>Header &amp; OK</title></head></html>"))
				return
			}
			if r.Host == "override.example" {
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte("host-override"))
				return
			}
			// Chunked response (ContentLength == -1 on client)
			w.WriteHeader(http.StatusOK)
			flusher, ok := w.(http.Flusher)
			_, _ = w.Write([]byte("hello "))
			if ok {
				flusher.Flush()
			}
			_, _ = w.Write([]byte("world"))

		case r.Method == http.MethodPost && r.URL.Path == "/items":
			vals := r.Header.Values("X-Multi")
			body := fmt.Sprintf("post:%s:%s", strings.Join(vals, ","), r.Header.Get("X-Other"))
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(body))

		case r.Method == http.MethodGet && r.URL.Path == "/itemstest":
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte("nope"))

		case r.Method == http.MethodHead && r.URL.Path == "/items":
			w.Header().Set("Content-Length", "999")
			w.WriteHeader(http.StatusNoContent)

		case r.URL.Path == "/redirect":
			http.Redirect(w, r, "/items", http.StatusFound)

		case r.URL.Path == "/slow":
			select {
			case <-time.After(300 * time.Millisecond):
				w.WriteHeader(http.StatusOK)
			case <-r.Context().Done():
			}

		default:
			w.WriteHeader(http.StatusTeapot)
		}
	}))
	defer srv.Close()

	input := strings.Join([]string{
		`{base}/{path}`,
		`{base}/{path}test`,
		`{base}/{path} -H "Myheader: value"`,
		`{base}/{path} -H "X-Multi: one" -H "X-Multi: two" -H "X-Other: yes" | POST`,
		`{base}/{path} -H "Host: override.example"`,
		`{base}/{path} | HEAD`,
		`{base}/redirect`,
		`{base}/slow`,
	}, "\n")

	cases, err := parser.Parse(strings.NewReader(input), srv.URL, "/items")
	if err != nil {
		t.Fatalf("Parse() error: %v", err)
	}

	results := Run(context.Background(), cases, Options{
		Workers:         4,
		Timeout:         100 * time.Millisecond,
		FollowRedirects: false,
	})

	if len(results) != len(cases) {
		t.Fatalf("got %d results, want %d", len(results), len(cases))
	}

	assertResult := func(idx, wantCode int, wantSize int64, wantTitle string) {
		t.Helper()
		r := results[idx]
		if r.Err != nil {
			t.Fatalf("case %d (%s) unexpected error: %v", idx, r.Case.Raw, r.Err)
		}
		if r.StatusCode != wantCode || r.Size != wantSize || r.Title != wantTitle {
			t.Fatalf("case %d (%s) got status=%d size=%d title=%q, want status=%d size=%d title=%q",
				idx, r.Case.Raw, r.StatusCode, r.Size, r.Title, wantCode, wantSize, wantTitle)
		}
	}

	headerHTML := "<html><head><title>Header &amp; OK</title></head></html>"
	assertResult(0, http.StatusOK, int64(len("hello world")), "")
	assertResult(1, http.StatusNotFound, int64(len("nope")), "")
	assertResult(2, http.StatusAccepted, int64(len(headerHTML)), "Header & OK")
	assertResult(3, http.StatusCreated, int64(len("post:one,two:yes")), "")
	assertResult(4, http.StatusOK, int64(len("host-override")), "")
	assertResult(5, http.StatusNoContent, 0, "")
	if results[6].Err != nil || results[6].StatusCode != http.StatusFound {
		t.Fatalf("redirect case expected 302 without following, got status=%d err=%v", results[6].StatusCode, results[6].Err)
	}
	if results[7].Err == nil {
		t.Fatalf("slow case expected timeout error, got status=%d", results[7].StatusCode)
	}
}

func TestRunLargeHTMLCountsFullSizeAndExtractsTitle(t *testing.T) {
	prefix := "<!doctype html><html><head><title>Big Page</title></head><body>"
	padding := strings.Repeat("a", maxTitleScanBytes+50000)
	suffix := "</body></html>"
	fullBody := prefix + padding + suffix

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(fullBody))
	}))
	defer srv.Close()

	cases, err := parser.Parse(strings.NewReader("{base}/{path}\n"), srv.URL, "big")
	if err != nil {
		t.Fatalf("Parse() error: %v", err)
	}

	results := Run(context.Background(), cases, Options{Workers: 1, Timeout: 2 * time.Second})
	if len(results) != 1 || results[0].Err != nil {
		t.Fatalf("unexpected result: %#v", results)
	}
	if results[0].Size != int64(len(fullBody)) {
		t.Fatalf("got size %d, want %d", results[0].Size, len(fullBody))
	}
	if results[0].Title != "Big Page" {
		t.Fatalf("got title %q, want %q", results[0].Title, "Big Page")
	}
}

func TestRunSkipsTitleOnJSON(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"html":"<title>Not A Page</title>"}`))
	}))
	defer srv.Close()

	cases, err := parser.Parse(strings.NewReader("{base}/{path}\n"), srv.URL, "json")
	if err != nil {
		t.Fatalf("Parse() error: %v", err)
	}

	results := Run(context.Background(), cases, Options{Workers: 1, Timeout: 2 * time.Second})
	if len(results) != 1 || results[0].Err != nil {
		t.Fatalf("unexpected result: %#v", results)
	}
	if results[0].Title != "" {
		t.Fatalf("expected empty title for JSON response, got %q", results[0].Title)
	}
}

func TestExtractTitleEdgeCases(t *testing.T) {
	tests := []struct {
		name string
		html string
		want string
	}{
		{"basic", "<html><head><title>Hello</title></head></html>", "Hello"},
		{"uppercase and attrs", `<TITLE lang="en" data-rh="true">Dashboard</TITLE >`, "Dashboard"},
		{"multiline and entities", "<title>\n\tNews &amp; Updates\r\n  &#8212; Acme\n</title>", "News & Updates — Acme"},
		{"skips titlebar tag", "<titlebar>No</titlebar><title>Yes</title>", "Yes"},
		{"skips comment", "<!-- <title>Commented</title> --><title>Live</title>", "Live"},
		{"skips script", `<script>const x = "<title>Fake</title>";</script><title>Real</title>`, "Real"},
		{"skips style", `<style>/* <title>Fake</title> */</style><title>Styled</title>`, "Styled"},
		{"skips self closing", `<title /><title>Actual</title>`, "Actual"},
		{"utf8 before title", "<p>İstanbül 🚀</p><title>UTF-8 Safe</title>", "UTF-8 Safe"},
		{"strips control chars", "<title>Safe\x1b[31mText</title>", "Safe[31mText"},
		{"unclosed title", "<title>Broken", ""},
		{"no title", "<html><body>Hi</body></html>", ""},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := extractTitle([]byte(tc.html)); got != tc.want {
				t.Errorf("extractTitle() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestRunFollowRedirects(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/start" {
			http.Redirect(w, r, "/final", http.StatusFound)
			return
		}
		_, _ = w.Write([]byte("<html><title>Final Page</title></html>"))
	}))
	defer srv.Close()

	cases, err := parser.Parse(strings.NewReader("{base}/{path}\n"), srv.URL, "start")
	if err != nil {
		t.Fatalf("Parse() error: %v", err)
	}

	results := Run(context.Background(), cases, Options{
		Workers:         1,
		Timeout:         2 * time.Second,
		FollowRedirects: true,
	})

	if len(results) != 1 || results[0].Err != nil {
		t.Fatalf("unexpected result: %#v", results)
	}
	wantBody := "<html><title>Final Page</title></html>"
	if results[0].StatusCode != http.StatusOK || results[0].Size != int64(len(wantBody)) || results[0].Title != "Final Page" {
		t.Fatalf("got status=%d size=%d title=%q, want 200 %d %q",
			results[0].StatusCode, results[0].Size, results[0].Title, len(wantBody), "Final Page")
	}
	if results[0].FinalURL != srv.URL+"/final" {
		t.Fatalf("got FinalURL %q, want %q", results[0].FinalURL, srv.URL+"/final")
	}
}

func TestCalibrateDetectsMetricsAndPathEcho(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api" {
			w.Header().Set("Content-Type", "text/html; charset=UTF-8")
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte("<html><title>Denied</title><body>Access denied here</body></html>"))
			return
		}
		w.Header().Set("Content-Type", "text/plain")
		w.WriteHeader(http.StatusNotFound)
		_, _ = fmt.Fprintf(w, "Cannot GET %s", r.URL.Path)
	}))
	defer srv.Close()

	r := New(Options{Workers: 2, Timeout: 2 * time.Second})
	cal, err := r.Calibrate(context.Background(), srv.URL, "/api")
	if err != nil {
		t.Fatalf("Calibrate() error: %v", err)
	}
	if cal.Primary.Err != nil || !cal.HasSecond || !cal.HasNotFound {
		t.Fatalf("expected full calibration, got %#v", cal)
	}
	if cal.Primary.BodyHash != cal.Second.BodyHash {
		t.Fatalf("expected static body hash, got %q vs %q", cal.Primary.BodyHash, cal.Second.BodyHash)
	}
	if cal.Primary.ContentType != "text/html" {
		t.Fatalf("got ContentType %q, want text/html", cal.Primary.ContentType)
	}
	if cal.Primary.Words != 3 {
		t.Fatalf("got Words %d, want 3", cal.Primary.Words)
	}
	if cal.NotFound.StatusCode != http.StatusNotFound || cal.NotFoundPathEchoes != 1 {
		t.Fatalf("got NotFound status=%d echoes=%d, want 404 and 1", cal.NotFound.StatusCode, cal.NotFoundPathEchoes)
	}
}
