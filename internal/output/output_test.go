package output

import (
	"bytes"
	"errors"
	"os"
	"strings"
	"testing"

	"mytool/internal/parser"
	"mytool/internal/runner"
)

func TestWriteTablePlain(t *testing.T) {
	results := []runner.Result{
		{
			Case: parser.Case{
				Method: "GET",
				URL:    "https://example.com/api",
			},
			StatusCode: 200,
			Size:       128,
			Title:      "Dashboard",
		},
		{
			Case: parser.Case{
				Method: "POST",
				URL:    "https://example.com/api",
				Headers: []parser.Header{
					{Key: "Myheader", Value: "value"},
					{Key: "X-Two", Value: "2"},
				},
			},
			StatusCode: 403,
			Size:       19,
			Title:      "403 — Denied",
		},
		{
			Case: parser.Case{
				Method: "GET",
				URL:    "https://bad.local/api",
			},
			Err: errors.New("connection refused"),
		},
	}

	var buf bytes.Buffer
	if err := WriteTable(&buf, results, Options{Color: false}); err != nil {
		t.Fatalf("WriteTable() error: %v", err)
	}

	got := buf.String()
	wantLines := []string{
		"STATUS        SIZE  METHOD   TITLE         REQUEST",
		"200          128 B  GET      Dashboard     https://example.com/api",
		"403           19 B  POST     403 — Denied  https://example.com/api  [Myheader: value, X-Two: 2]",
		"ERR              -  GET      -             https://bad.local/api  (connection refused)",
	}

	lines := strings.Split(strings.TrimSuffix(got, "\n"), "\n")
	if len(lines) != len(wantLines) {
		t.Fatalf("got %d lines, want %d:\n%s", len(lines), len(wantLines), got)
	}
	for i := range wantLines {
		if lines[i] != wantLines[i] {
			t.Errorf("line %d:\ngot:  %q\nwant: %q", i, lines[i], wantLines[i])
		}
	}
}

func TestWriteTableTruncatesLongTitle(t *testing.T) {
	longTitle := "This Is An Extremely Long Page Title That Should Be Truncated Cleanly"
	results := []runner.Result{
		{
			Case:       parser.Case{Method: "GET", URL: "https://example.com"},
			StatusCode: 200,
			Size:       50,
			Title:      longTitle,
		},
	}

	var buf bytes.Buffer
	if err := WriteTable(&buf, results, Options{Color: false}); err != nil {
		t.Fatalf("WriteTable() error: %v", err)
	}

	wantTitle := "This Is An Extremely Long Page Title ..."
	if !strings.Contains(buf.String(), wantTitle) {
		t.Fatalf("expected truncated title %q in output:\n%s", wantTitle, buf.String())
	}
}

func TestWriteTableColor(t *testing.T) {
	results := []runner.Result{
		{
			Case:       parser.Case{Method: "GET", URL: "https://example.com/ok"},
			StatusCode: 200,
			Size:       4,
			Title:      "OK",
		},
		{
			Case:       parser.Case{Method: "GET", URL: "https://example.com/fail"},
			StatusCode: 500,
			Size:       12,
		},
	}

	var buf bytes.Buffer
	if err := WriteTable(&buf, results, Options{Color: true}); err != nil {
		t.Fatalf("WriteTable() error: %v", err)
	}

	got := buf.String()
	if !strings.Contains(got, ansiGreen) || !strings.Contains(got, ansiRed) || !strings.Contains(got, ansiReset) {
		t.Fatalf("expected ANSI color codes in output: %q", got)
	}
}

func TestSupportsColorRespectsNoColor(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	if SupportsColor(os.Stdout) {
		t.Fatal("SupportsColor() should be false when NO_COLOR is set")
	}
}
