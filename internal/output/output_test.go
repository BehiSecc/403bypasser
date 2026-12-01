package output

import (
	"bytes"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/BehiSecc/403bypasser/internal/diff"
	"github.com/BehiSecc/403bypasser/internal/parser"
	"github.com/BehiSecc/403bypasser/internal/runner"
)

func TestWriteReportWithFindingsAndSummary(t *testing.T) {
	base := runner.Result{
		Case:       parser.Case{Method: "GET", URL: "https://example.com/admin"},
		StatusCode: 403,
		Size:       148,
		Title:      "403 Forbidden",
	}
	nf := runner.Result{
		StatusCode: 404,
		Size:       162,
	}

	report := diff.Report{
		BaselineProbe: base,
		Baseline: &diff.Baseline{
			Primary:  base,
			NotFound: &nf,
		},
		Findings: []diff.Finding{
			{
				Result: runner.Result{
					Case: parser.Case{
						Method: "GET",
						URL:    "https://example.com/admin",
						Headers: []parser.Header{
							{Key: "Myheader", Value: "value"},
						},
					},
					StatusCode: 200,
					Size:       2400,
					Title:      "Admin Panel",
				},
				Reasons: []string{"status", "title", "size (+2252 B)"},
			},
			{
				Result: runner.Result{
					Case: parser.Case{
						Method: "GET",
						URL:    "https://bad.local/admin",
					},
					Err: errors.New("connection refused"),
				},
				Reasons: []string{"error"},
			},
		},
		MatchedBaseline: 4,
		MatchedNotFound: 2,
	}

	var buf bytes.Buffer
	if err := WriteReport(&buf, report, Options{Color: false}); err != nil {
		t.Fatalf("WriteReport() error: %v", err)
	}

	wantLines := []string{
		`BASELINE  403  148 B  GET  "403 Forbidden"  https://example.com/admin`,
		"",
		"STATUS        SIZE  METHOD   TITLE        REQUEST",
		"200         2400 B  GET      Admin Panel  https://example.com/admin  [Myheader: value]",
		"ERR              -  GET      -            https://bad.local/admin  (connection refused)",
		"",
		"4 matched baseline, 2 matched not-found (404, 162 B)",
	}

	got := strings.Split(strings.TrimSuffix(buf.String(), "\n"), "\n")
	if len(got) != len(wantLines) {
		t.Fatalf("got %d lines, want %d:\n%s", len(got), len(wantLines), buf.String())
	}
	for i := range wantLines {
		if got[i] != wantLines[i] {
			t.Errorf("line %d:\ngot:  %q\nwant: %q", i, got[i], wantLines[i])
		}
	}
}

func TestWriteReportNoDifferences(t *testing.T) {
	base := runner.Result{
		Case:       parser.Case{Method: "GET", URL: "https://example.com/api"},
		StatusCode: 200,
		Size:       50,
	}
	report := diff.Report{
		BaselineProbe:   base,
		Baseline:        &diff.Baseline{Primary: base, BaselineIsNotFound: true},
		MatchedBaseline: 5,
	}

	var buf bytes.Buffer
	if err := WriteReport(&buf, report, Options{Color: false}); err != nil {
		t.Fatalf("WriteReport() error: %v", err)
	}

	out := buf.String()
	if !strings.Contains(out, "(matches not-found)") {
		t.Fatalf("expected soft-404 note in baseline line:\n%s", out)
	}
	if !strings.Contains(out, "No differences found (5 matched baseline).") {
		t.Fatalf("expected no-differences message:\n%s", out)
	}
}

func TestWriteReportBaselineFailedFallback(t *testing.T) {
	report := diff.Report{
		BaselineProbe: runner.Result{
			Case: parser.Case{Method: "GET", URL: "https://bad.local/api"},
			Err:  errors.New("dial error"),
		},
		Findings: []diff.Finding{
			{
				Result: runner.Result{
					Case:       parser.Case{Method: "GET", URL: "https://bad.local/api"},
					StatusCode: 200,
					Size:       10,
					Title:      "Recovered",
				},
			},
		},
	}

	var buf bytes.Buffer
	if err := WriteReport(&buf, report, Options{Color: false}); err != nil {
		t.Fatalf("WriteReport() error: %v", err)
	}

	out := buf.String()
	if !strings.Contains(out, "BASELINE  ERR  GET  https://bad.local/api  (dial error)") {
		t.Fatalf("missing baseline error line:\n%s", out)
	}
	if !strings.Contains(out, "Recovered") {
		t.Fatalf("expected fallback table with finding:\n%s", out)
	}
}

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

	wantTitle := "This Is An Extremely Long Page Ti..."
	if !strings.Contains(buf.String(), wantTitle) {
		t.Fatalf("expected truncated title %q in output:\n%s", wantTitle, buf.String())
	}
}

func TestWriteReportColor(t *testing.T) {
	base := runner.Result{
		Case:       parser.Case{Method: "GET", URL: "https://example.com/ok"},
		StatusCode: 403,
		Size:       10,
	}
	report := diff.Report{
		BaselineProbe: base,
		Baseline:      &diff.Baseline{Primary: base},
		Findings: []diff.Finding{
			{
				Result: runner.Result{
					Case:       parser.Case{Method: "GET", URL: "https://example.com/ok"},
					StatusCode: 200,
					Size:       50,
					Title:      "OK",
				},
				Reasons: []string{"status"},
			},
		},
	}

	var buf bytes.Buffer
	if err := WriteReport(&buf, report, Options{Color: true}); err != nil {
		t.Fatalf("WriteReport() error: %v", err)
	}

	got := buf.String()
	if !strings.Contains(got, ansiGreen) || !strings.Contains(got, ansiYellow) || !strings.Contains(got, ansiReset) {
		t.Fatalf("expected ANSI color codes in output: %q", got)
	}
}

func TestSupportsColorRespectsNoColor(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	if SupportsColor(os.Stdout) {
		t.Fatal("SupportsColor() should be false when NO_COLOR is set")
	}
}

func TestWriteReportShowsRedirectsAndHiddenDiffReasons(t *testing.T) {
	base := runner.Result{
		Case:       parser.Case{Method: "GET", URL: "https://example.com/admin"},
		StatusCode: 302,
		Size:       0,
		Location:   "/login",
	}

	report := diff.Report{
		BaselineProbe: base,
		Baseline:      &diff.Baseline{Primary: base},
		Findings: []diff.Finding{
			{
				Result: runner.Result{
					Case: parser.Case{
						Method:  "GET",
						URL:     "https://example.com/admin",
						Headers: []parser.Header{{Key: "Host", Value: "localhost"}},
					},
					StatusCode: 302,
					Size:       0,
					Location:   "/dashboard",
				},
				Reasons: []string{"location -> /dashboard"},
			},
			{
				Result: runner.Result{
					Case:       parser.Case{Method: "GET", URL: "https://example.com/admin/"},
					StatusCode: 200,
					Size:       120,
					Title:      "Panel",
					FinalURL:   "https://example.com/panel",
				},
				Reasons: []string{"status", "redirect -> https://example.com/panel", "title", "size (+120 B)"},
			},
			{
				Result: runner.Result{
					Case:       parser.Case{Method: "GET", URL: "https://example.com/admin"},
					StatusCode: 302,
					Size:       0,
				},
				Reasons: []string{"no location"},
			},
			{
				Result: runner.Result{
					Case:       parser.Case{Method: "GET", URL: "https://example.com/admin"},
					StatusCode: 302,
					Size:       0,
					Location:   "/login",
				},
				Reasons: []string{"type (application/json)", "body"},
			},
		},
	}

	var buf bytes.Buffer
	if err := WriteReport(&buf, report, Options{Color: false}); err != nil {
		t.Fatalf("WriteReport() error: %v", err)
	}

	wantLines := []string{
		"BASELINE  302  0 B  GET  https://example.com/admin  -> /login",
		"",
		"STATUS        SIZE  METHOD   TITLE  REQUEST",
		"302            0 B  GET      -      https://example.com/admin  [Host: localhost]  -> /dashboard",
		"200          120 B  GET      Panel  https://example.com/admin/  -> https://example.com/panel",
		"302            0 B  GET      -      https://example.com/admin  (diff: no location)",
		"302            0 B  GET      -      https://example.com/admin  -> /login  (diff: type (application/json), body)",
	}

	got := strings.Split(strings.TrimSuffix(buf.String(), "\n"), "\n")
	if len(got) != len(wantLines) {
		t.Fatalf("got %d lines, want %d:\n%s", len(got), len(wantLines), buf.String())
	}
	for i := range wantLines {
		if got[i] != wantLines[i] {
			t.Errorf("line %d:\ngot:  %q\nwant: %q", i, got[i], wantLines[i])
		}
	}
}
