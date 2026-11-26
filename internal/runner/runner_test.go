package runner

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"mytool/internal/parser"
)

func TestRunExecutesCasesAndPreservesOrder(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/items":
			if r.Header.Get("Myheader") == "value" {
				w.WriteHeader(http.StatusAccepted)
				_, _ = w.Write([]byte("header-ok"))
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

	assertResult := func(idx, wantCode int, wantSize int64) {
		t.Helper()
		r := results[idx]
		if r.Err != nil {
			t.Fatalf("case %d (%s) unexpected error: %v", idx, r.Case.Raw, r.Err)
		}
		if r.StatusCode != wantCode || r.Size != wantSize {
			t.Fatalf("case %d (%s) got status=%d size=%d, want status=%d size=%d",
				idx, r.Case.Raw, r.StatusCode, r.Size, wantCode, wantSize)
		}
	}

	assertResult(0, http.StatusOK, int64(len("hello world")))
	assertResult(1, http.StatusNotFound, int64(len("nope")))
	assertResult(2, http.StatusAccepted, int64(len("header-ok")))
	assertResult(3, http.StatusCreated, int64(len("post:one,two:yes")))
	assertResult(4, http.StatusOK, int64(len("host-override")))
	assertResult(5, http.StatusNoContent, 0)
	if results[6].Err != nil || results[6].StatusCode != http.StatusFound {
		t.Fatalf("redirect case expected 302 without following, got status=%d err=%v", results[6].StatusCode, results[6].Err)
	}
	if results[7].Err == nil {
		t.Fatalf("slow case expected timeout error, got status=%d", results[7].StatusCode)
	}
}

func TestRunFollowRedirects(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/start" {
			http.Redirect(w, r, "/final", http.StatusFound)
			return
		}
		_, _ = w.Write([]byte("arrived"))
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
	if results[0].StatusCode != http.StatusOK || results[0].Size != int64(len("arrived")) {
		t.Fatalf("got status=%d size=%d, want 200 and %d", results[0].StatusCode, results[0].Size, len("arrived"))
	}
}
