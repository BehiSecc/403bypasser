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
		"STATUS        SIZE  METHOD   REQUEST",
		"200          128 B  GET      https://example.com/api",
		"403           19 B  POST     https://example.com/api  [Myheader: value, X-Two: 2]",
		"ERR              -  GET      https://bad.local/api  (connection refused)",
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

func TestWriteTableColor(t *testing.T) {
	results := []runner.Result{
		{
			Case:       parser.Case{Method: "GET", URL: "https://example.com/ok"},
			StatusCode: 200,
			Size:       4,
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
