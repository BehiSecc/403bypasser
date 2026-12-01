package main

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCLIEndToEndDiffsByDefault(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/secret" && r.Header.Get("Myheader") == "value":
			w.Header().Set("Content-Type", "text/html")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("<html><title>Admin Panel</title></html>"))
		case r.Method == http.MethodPost && r.URL.Path == "/secret":
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"ok":true}`))
		case r.URL.Path == "/secret":
			w.Header().Set("Content-Type", "text/html")
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte("<html><title>Forbidden</title></html>"))
		default:
			w.Header().Set("Content-Type", "text/html")
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte("<html><title>Not Found</title></html>"))
		}
	}))
	defer srv.Close()

	casesPath := filepath.Join(t.TempDir(), "cases.txt")
	content := strings.Join([]string{
		`{base}/{path}`,
		`{base}/{path}test`,
		`{base}/{path} -H "Myheader: value"`,
		`{base}/{path} | POST`,
	}, "\n")
	if err := os.WriteFile(casesPath, []byte(content), 0o600); err != nil {
		t.Fatalf("write cases file: %v", err)
	}

	var stdout, stderr bytes.Buffer
	code := run(context.Background(), []string{"-c", casesPath, srv.URL, "/secret"}, &stdout, &stderr, false)
	if code != 0 {
		t.Fatalf("run() exit code = %d, stderr = %s", code, stderr.String())
	}

	out := stdout.String()
	for _, want := range []string{
		`BASELINE  403  37 B  GET  "Forbidden"  ` + srv.URL + `/secret`,
		"STATUS        SIZE  METHOD   TITLE        REQUEST",
		"200           39 B  GET      Admin Panel  " + srv.URL + "/secret  [Myheader: value]",
		"201           11 B  POST     -            " + srv.URL + "/secret",
		"1 matched baseline, 1 matched not-found (404, 37 B)",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("stdout missing %q\nfull output:\n%s", want, out)
		}
	}

	// Generic 404 (/secrettest) should be collapsed into the not-found summary, not listed as a finding.
	if strings.Contains(out, "/secrettest") {
		t.Errorf("expected /secrettest to be collapsed into not-found summary, got:\n%s", out)
	}
}

func TestCLIValidationErrors(t *testing.T) {
	var stdout, stderr bytes.Buffer

	if code := run(context.Background(), []string{}, &stdout, &stderr, false); code != 2 {
		t.Fatalf("missing args exit code = %d, want 2", code)
	}

	stderr.Reset()
	if code := run(context.Background(), []string{"https://example.com", "/api", "-c", "other.txt"}, &stdout, &stderr, false); code != 2 {
		t.Fatalf("trailing flag exit code = %d, want 2", code)
	}
	if !strings.Contains(stderr.String(), "place flags before <url> <path>") {
		t.Fatalf("expected helpful flag ordering hint, got: %s", stderr.String())
	}

	stderr.Reset()
	if code := run(context.Background(), []string{"-c", "nonexistent.txt", "https://example.com", "/api"}, &stdout, &stderr, false); code != 1 {
		t.Fatalf("missing file exit code = %d, want 1", code)
	}

	stderr.Reset()
	if code := run(context.Background(), []string{"-H", "InvalidHeader", "https://example.com", "/api"}, &stdout, &stderr, false); code != 2 {
		t.Fatalf("invalid -H exit code = %d, want 2", code)
	}
}

func TestCLIBuiltInCasesGlobalHeadersAndRedirectOutput(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Cookie") != "sid=secret" {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte("unauthorized"))
			return
		}
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/admin/":
			w.Header().Set("Location", "/dashboard")
			w.WriteHeader(http.StatusFound)
		case r.URL.Path == "/admin":
			w.Header().Set("Content-Type", "text/html")
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte("<html><title>Forbidden</title></html>"))
		default:
			w.Header().Set("Content-Type", "text/html")
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte("<html><title>Not Found</title></html>"))
		}
	}))
	defer srv.Close()

	// Run from a temp directory with no local cases.txt to verify embedded cases work anywhere.
	origWD, err := os.Getwd()
	if err != nil {
		t.Fatalf("Getwd: %v", err)
	}
	if err := os.Chdir(t.TempDir()); err != nil {
		t.Fatalf("Chdir: %v", err)
	}
	defer func() { _ = os.Chdir(origWD) }()

	var stdout, stderr bytes.Buffer
	code := run(context.Background(), []string{"-H", "Cookie: sid=secret", "-w", "4", srv.URL, "/admin"}, &stdout, &stderr, false)
	if code != 0 {
		t.Fatalf("run() exit code = %d, stderr = %s", code, stderr.String())
	}

	out := stdout.String()
	for _, want := range []string{
		`BASELINE  403  37 B  GET  "Forbidden"  ` + srv.URL + `/admin`,
		"302            0 B  GET      -      " + srv.URL + "/admin/  -> /dashboard",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("stdout missing %q\nfull output:\n%s", want, out)
		}
	}
}
