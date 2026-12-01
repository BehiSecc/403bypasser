package diff

import (
	"errors"
	"net/http"
	"reflect"
	"testing"

	"github.com/BehiSecc/403bypasser/internal/parser"
	"github.com/BehiSecc/403bypasser/internal/runner"
)

func makeResult(method, rawURL string, code int, size int64, words int, hash, title, ct, loc string) runner.Result {
	return runner.Result{
		Case:          parser.Case{Method: method, URL: rawURL},
		StatusCode:    code,
		Size:          size,
		ContentLength: size,
		Words:         words,
		BodyHash:      hash,
		Title:         title,
		ContentType:   ct,
		Location:      loc,
	}
}

func TestAnalyzeStaticBaselineCatchesAllSignals(t *testing.T) {
	base := makeResult("GET", "https://example.com/admin", 403, 148, 12, "hash-base", "403 Forbidden", "text/html", "")
	nf := makeResult("GET", "https://example.com/admin-403bypasser-nf-1234", 404, 162, 14, "hash-404", "404 Not Found", "text/html", "")

	cal := runner.Calibration{
		Primary:     base,
		Second:      base,
		HasSecond:   true,
		NotFound:    nf,
		HasNotFound: true,
	}

	headSame := makeResult("HEAD", "https://example.com/admin", 403, 0, 0, "hash-empty", "", "text/html", "")
	headSame.ContentLength = 148

	headDiff := makeResult("HEAD", "https://example.com/admin", 200, 0, 0, "hash-empty", "", "text/html", "")
	headDiff.ContentLength = 2400

	results := []runner.Result{
		base, // matches baseline
		headSame,
		makeResult("GET", "https://example.com/admintest", 404, 162, 14, "hash-404", "404 Not Found", "text/html", ""), // matches not-found
		makeResult("GET", "https://example.com/admin", 200, 2400, 180, "hash-ok", "Admin Panel", "text/html", ""),
		makeResult("GET", "https://example.com/admin", 403, 148, 12, "hash-different-same-size", "403 Forbidden", "text/html", ""),
		makeResult("GET", "https://example.com/admin", 403, 148, 16, "hash-words", "403 Forbidden", "text/html", ""),
		makeResult("GET", "https://example.com/admin", 403, 148, 12, "hash-json", "403 Forbidden", "application/json", ""),
		makeResult("GET", "https://example.com/admin", 302, 148, 12, "hash-base", "403 Forbidden", "text/html", "/login"),
		headDiff,
		{Case: parser.Case{Method: "GET", URL: "https://example.com/err"}, Err: errors.New("timeout")},
	}

	report := Analyze(cal, results)

	if report.Baseline == nil || !report.Baseline.StaticBody {
		t.Fatalf("expected static baseline, got %#v", report.Baseline)
	}
	if report.MatchedBaseline != 2 {
		t.Fatalf("MatchedBaseline = %d, want 2", report.MatchedBaseline)
	}
	if report.MatchedNotFound != 1 {
		t.Fatalf("MatchedNotFound = %d, want 1", report.MatchedNotFound)
	}

	wantReasons := [][]string{
		{"status", "title", "size (+2252 B)"},
		{"body"},
		{"words (+4)"},
		{"type (application/json)", "body"},
		{"status", "location -> /login"},
		{"status", "size (+2252 B)"},
		{"error"},
	}

	if len(report.Findings) != len(wantReasons) {
		t.Fatalf("got %d findings, want %d: %#v", len(report.Findings), len(wantReasons), report.Findings)
	}
	for i, want := range wantReasons {
		if !reflect.DeepEqual(report.Findings[i].Reasons, want) {
			t.Errorf("finding %d reasons = %v, want %v", i, report.Findings[i].Reasons, want)
		}
	}
}

func TestAnalyzeDynamicBaselineSuppressesJitter(t *testing.T) {
	p1 := makeResult("GET", "https://example.com/app", 200, 1200, 80, "hash-1", "App", "text/html", "")
	p2 := makeResult("GET", "https://example.com/app", 200, 1204, 80, "hash-2", "App", "text/html", "")

	cal := runner.Calibration{
		Primary:   p1,
		Second:    p2,
		HasSecond: true,
	}

	results := []runner.Result{
		// Different hash and +6B timestamp drift -> should match baseline
		makeResult("GET", "https://example.com/app", 200, 1206, 80, "hash-3", "App", "text/html", ""),
		// Real difference -> should surface
		makeResult("GET", "https://example.com/app", 200, 1950, 140, "hash-4", "Admin", "text/html", ""),
	}

	report := Analyze(cal, results)
	if report.Baseline.StaticBody {
		t.Fatal("expected StaticBody = false for dynamic baseline")
	}
	if report.MatchedBaseline != 1 {
		t.Fatalf("MatchedBaseline = %d, want 1", report.MatchedBaseline)
	}
	if len(report.Findings) != 1 {
		t.Fatalf("got %d findings, want 1", len(report.Findings))
	}
	want := []string{"title", "size (+750 B)"}
	if !reflect.DeepEqual(report.Findings[0].Reasons, want) {
		t.Fatalf("reasons = %v, want %v", report.Findings[0].Reasons, want)
	}
}

func TestAnalyzeReflectedNotFoundAndSoft404(t *testing.T) {
	base := makeResult("GET", "https://example.com/api", 403, 100, 10, "hash-403", "Denied", "text/html", "")
	// Server echoes "/api-403bypasser-nf-12345678" (27 chars) once in the 404 body
	nf := makeResult("GET", "https://example.com/api-403bypasser-nf-12345678", 404, 40, 3, "hash-nf1", "", "text/plain", "")

	cal := runner.Calibration{
		Primary:            base,
		Second:             base,
		HasSecond:          true,
		NotFound:           nf,
		HasNotFound:        true,
		NotFoundPathEchoes: 1,
	}

	// "/apitest" (8 chars) -> 19 bytes shorter than nf URL -> 25 B, 3 words -> matches echoed 404
	reflected404 := makeResult("GET", "https://example.com/apitest", 404, 25, 3, "hash-nf2", "", "text/plain", "")
	// Genuine custom 404 with a bigger JSON body -> must NOT be hidden
	custom404 := makeResult("GET", "https://example.com/api2", 404, 95, 9, "hash-custom", "", "application/json", "")

	report := Analyze(cal, []runner.Result{reflected404, custom404})
	if report.MatchedNotFound != 1 {
		t.Fatalf("MatchedNotFound = %d, want 1", report.MatchedNotFound)
	}
	if len(report.Findings) != 1 || report.Findings[0].Result.Case.URL != "https://example.com/api2" {
		t.Fatalf("unexpected findings: %#v", report.Findings)
	}
}

func TestAnalyzeStaticSoft404DoesNotHideReal200(t *testing.T) {
	base := makeResult("GET", "https://example.com/admin", 403, 148, 12, "hash-403", "403", "text/html", "")
	// SPA catch-all returns static 200 "Home"
	nf := makeResult("GET", "https://example.com/admin-403bypasser-nf-abcd1234", 200, 500, 40, "hash-spa", "Home", "text/html", "")

	cal := runner.Calibration{
		Primary:     base,
		Second:      base,
		HasSecond:   true,
		NotFound:    nf,
		HasNotFound: true,
	}

	spaHit := makeResult("GET", "https://example.com/admintest", 200, 500, 40, "hash-spa", "Home", "text/html", "")
	// Real 200 page with same title "Home" and only 12 bytes different -> MUST NOT be suppressed
	realHit := makeResult("GET", "https://example.com/admin", 200, 512, 41, "hash-real", "Home", "text/html", "")

	report := Analyze(cal, []runner.Result{spaHit, realHit})
	if report.MatchedNotFound != 1 {
		t.Fatalf("MatchedNotFound = %d, want 1", report.MatchedNotFound)
	}
	if len(report.Findings) != 1 || report.Findings[0].Result.BodyHash != "hash-real" {
		t.Fatalf("real 200 page was wrongly suppressed: %#v", report.Findings)
	}
}

func TestAnalyzeRedirectLocationChange(t *testing.T) {
	base := makeResult("GET", "https://example.com/admin", 302, 0, 0, "empty", "", "", "/login")
	cal := runner.Calibration{Primary: base, Second: base, HasSecond: true}

	same := makeResult("GET", "https://example.com/admin", 302, 0, 0, "empty", "", "", "/login")
	diffLoc := makeResult("GET", "https://example.com/admin", 302, 0, 0, "empty", "", "", "/dashboard")

	report := Analyze(cal, []runner.Result{same, diffLoc})
	if report.MatchedBaseline != 1 || len(report.Findings) != 1 {
		t.Fatalf("got matched=%d findings=%d, want 1 and 1", report.MatchedBaseline, len(report.Findings))
	}
	if !reflect.DeepEqual(report.Findings[0].Reasons, []string{"location -> /dashboard"}) {
		t.Fatalf("reasons = %v, want [location -> /dashboard]", report.Findings[0].Reasons)
	}
}

func TestAnalyzeFollowedRedirectNotSuppressedByNotFound(t *testing.T) {
	base := makeResult("GET", "https://example.com/admin", 403, 100, 10, "hash-403", "Denied", "text/html", "")
	nf := makeResult("GET", "https://example.com/admin-a1b2c3d4", 200, 500, 40, "hash-spa", "Home", "text/html", "")

	cal := runner.Calibration{
		Primary:     base,
		Second:      base,
		HasSecond:   true,
		NotFound:    nf,
		HasNotFound: true,
	}

	redirected := makeResult("GET", "https://example.com/admin/", 200, 500, 40, "hash-spa", "Home", "text/html", "")
	redirected.FinalURL = "https://example.com/home"

	report := Analyze(cal, []runner.Result{redirected})
	if report.MatchedNotFound != 0 || len(report.Findings) != 1 {
		t.Fatalf("expected followed redirect to surface as finding, got matchedNotFound=%d findings=%#v", report.MatchedNotFound, report.Findings)
	}
}

func TestAnalyzeBaselineFailedFallback(t *testing.T) {
	cal := runner.Calibration{
		Primary: runner.Result{
			Case: parser.Case{Method: http.MethodGet, URL: "https://bad.local/api"},
			Err:  errors.New("connection refused"),
		},
	}
	res := makeResult("GET", "https://bad.local/api", 200, 10, 2, "h", "", "text/plain", "")
	report := Analyze(cal, []runner.Result{res})
	if report.Baseline != nil {
		t.Fatal("expected nil Baseline when primary probe failed")
	}
	if len(report.Findings) != 1 {
		t.Fatalf("expected all results returned on fallback, got %d", len(report.Findings))
	}
}

func TestAnalyzeBaselineMatchesEchoedNotFoundSuppressesMethodPathNoise(t *testing.T) {
	base := makeResult("GET", "https://example.com/missing", 404, 19, 3, "h-get", "", "text/plain", "")
	nf := makeResult("GET", "https://example.com/missing-403bypasser-nf-12345678", 404, 38, 3, "h-nf", "", "text/plain", "")

	cal := runner.Calibration{
		Primary:            base,
		Second:             base,
		HasSecond:          true,
		NotFound:           nf,
		HasNotFound:        true,
		NotFoundPathEchoes: 1,
	}

	results := []runner.Result{
		base,
		makeResult("GET", "https://example.com/missingtest", 404, 23, 3, "h-test", "", "text/plain", ""),
		makeResult("POST", "https://example.com/missing", 404, 20, 3, "h-post", "", "text/plain", ""),
		makeResult("GET", "https://example.com/missing", 200, 120, 15, "h-real", "Found", "text/html", ""),
	}

	report := Analyze(cal, results)
	if !report.Baseline.BaselineIsNotFound {
		t.Fatal("expected BaselineIsNotFound = true")
	}
	if report.MatchedBaseline != 1 || report.MatchedNotFound != 2 {
		t.Fatalf("got matchedBaseline=%d matchedNotFound=%d, want 1 and 2", report.MatchedBaseline, report.MatchedNotFound)
	}
	if len(report.Findings) != 1 || report.Findings[0].Result.StatusCode != 200 {
		t.Fatalf("expected only real 200 finding, got %#v", report.Findings)
	}
}
