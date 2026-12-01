package diff

import (
	"fmt"
	"net/http"
	"net/url"

	"github.com/BehiSecc/403bypasser/internal/runner"
)

const maxLocationDisplay = 60

// Baseline describes the calibrated normal and not-found response profiles.
type Baseline struct {
	Primary            runner.Result
	NotFound           *runner.Result
	NotFoundPathEchoes int
	StaticBody         bool
	SizeTolerance      int64
	WordTolerance      int
	BaselineIsNotFound bool
}

// Finding represents a case that differed from the baseline or errored.
type Finding struct {
	Result  runner.Result
	Reasons []string
}

// Report summarizes all cases compared against the calibrated baseline.
type Report struct {
	Baseline        *Baseline
	BaselineProbe   runner.Result
	Findings        []Finding
	MatchedBaseline int
	MatchedNotFound int
}

// Analyze builds a Baseline from calibration probes and filters results to findings.
func Analyze(cal runner.Calibration, results []runner.Result) Report {
	report := Report{
		BaselineProbe: cal.Primary,
	}

	if cal.Primary.Err != nil {
		report.Findings = make([]Finding, len(results))
		for i, res := range results {
			var reasons []string
			if res.Err != nil {
				reasons = []string{"error"}
			}
			report.Findings[i] = Finding{Result: res, Reasons: reasons}
		}
		return report
	}

	b := buildBaseline(cal)
	report.Baseline = &b

	for _, res := range results {
		if res.Err != nil {
			report.Findings = append(report.Findings, Finding{
				Result:  res,
				Reasons: []string{"error"},
			})
			continue
		}

		reasons := compareToBaseline(b, res)
		if len(reasons) == 0 {
			report.MatchedBaseline++
			continue
		}

		if b.NotFound != nil && matchesNotFound(b, res) {
			report.MatchedNotFound++
			continue
		}

		report.Findings = append(report.Findings, Finding{
			Result:  res,
			Reasons: reasons,
		})
	}

	return report
}

func buildBaseline(cal runner.Calibration) Baseline {
	b := Baseline{
		Primary:    cal.Primary,
		StaticBody: true,
	}

	if cal.HasSecond {
		p1, p2 := cal.Primary, cal.Second
		if p1.BodyHash != p2.BodyHash || p1.Size != p2.Size || p1.Words != p2.Words {
			b.StaticBody = false
			sizeJitter := abs64(p1.Size - p2.Size)
			wordJitter := absInt(p1.Words - p2.Words)
			pctTol := min(p1.Size/100, 128)
			b.SizeTolerance = max(sizeJitter*3+16, pctTol)
			b.WordTolerance = max(wordJitter*2+2, 2)
		}
	}

	if cal.HasNotFound {
		nf := cal.NotFound
		b.NotFound = &nf
		b.NotFoundPathEchoes = cal.NotFoundPathEchoes
		b.BaselineIsNotFound = matchesNotFound(b, cal.Primary)
	}

	return b
}

func compareToBaseline(b Baseline, res runner.Result) []string {
	base := b.Primary
	var reasons []string

	if res.StatusCode != base.StatusCode {
		reasons = append(reasons, "status")
	}

	if res.Location != base.Location {
		if res.Location != "" {
			reasons = append(reasons, "location -> "+truncateRunes(res.Location, maxLocationDisplay))
		} else {
			reasons = append(reasons, "no location")
		}
	} else if res.FinalURL != base.FinalURL && (res.FinalURL != "" || base.FinalURL != "") {
		if res.FinalURL != "" {
			reasons = append(reasons, "redirect -> "+truncateRunes(res.FinalURL, maxLocationDisplay))
		} else {
			reasons = append(reasons, "no redirect")
		}
	}

	if res.ContentType != base.ContentType && !(res.Case.Method == http.MethodHead && res.ContentType == "") {
		if res.ContentType != "" {
			reasons = append(reasons, "type ("+res.ContentType+")")
		} else {
			reasons = append(reasons, "no type")
		}
	}

	// HEAD requests never carry a response body; compare Content-Length header when available.
	if res.Case.Method == http.MethodHead {
		if res.ContentLength >= 0 && abs64(res.ContentLength-base.Size) > b.SizeTolerance {
			reasons = append(reasons, fmt.Sprintf("size (%+d B)", res.ContentLength-base.Size))
		}
		return reasons
	}

	if res.Title != base.Title {
		reasons = append(reasons, "title")
	}

	sizeDelta := res.Size - base.Size
	wordDelta := res.Words - base.Words

	sizeChanged := abs64(sizeDelta) > b.SizeTolerance
	wordsChanged := absInt(wordDelta) > b.WordTolerance

	switch {
	case sizeChanged:
		reasons = append(reasons, fmt.Sprintf("size (%+d B)", sizeDelta))
	case wordsChanged:
		reasons = append(reasons, fmt.Sprintf("words (%+d)", wordDelta))
	case b.StaticBody && res.BodyHash != base.BodyHash:
		reasons = append(reasons, "body")
	}

	return reasons
}

func matchesNotFound(b Baseline, res runner.Result) bool {
	nf := b.NotFound
	if nf == nil {
		return false
	}

	if res.StatusCode != nf.StatusCode || res.Location != nf.Location || res.FinalURL != nf.FinalURL {
		return false
	}
	if res.ContentType != nf.ContentType && !(res.Case.Method == http.MethodHead && res.ContentType == "") {
		return false
	}

	if res.Case.Method == http.MethodHead {
		if res.ContentLength < 0 {
			return true
		}
		sizeTol := max(b.SizeTolerance, 16)
		if b.NotFoundPathEchoes > 0 {
			pathDelta := abs64(int64(len(urlPath(res.Case.URL)) - len(urlPath(nf.Case.URL))))
			methodDelta := abs64(int64(len(res.Case.Method) - len(nf.Case.Method)))
			sizeTol += pathDelta*int64(b.NotFoundPathEchoes) + methodDelta + 8
		}
		return abs64(res.ContentLength-nf.Size) <= sizeTol
	}

	if res.Title != nf.Title {
		return false
	}
	if res.BodyHash == nf.BodyHash {
		return true
	}

	if b.NotFoundPathEchoes > 0 {
		pathDelta := abs64(int64(len(urlPath(res.Case.URL)) - len(urlPath(nf.Case.URL))))
		methodDelta := abs64(int64(len(res.Case.Method) - len(nf.Case.Method)))
		sizeTol := b.SizeTolerance + pathDelta*int64(b.NotFoundPathEchoes) + methodDelta + 8
		wordTol := max(b.WordTolerance, 1)
		return abs64(res.Size-nf.Size) <= sizeTol && absInt(res.Words-nf.Words) <= wordTol
	}

	if b.StaticBody {
		return false
	}

	return abs64(res.Size-nf.Size) <= b.SizeTolerance && absInt(res.Words-nf.Words) <= b.WordTolerance
}

func urlPath(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	return u.RequestURI()
}

func truncateRunes(s string, maxLen int) string {
	runes := []rune(s)
	if len(runes) <= maxLen {
		return s
	}
	if maxLen < 4 {
		return string(runes[:maxLen])
	}
	return string(runes[:maxLen-3]) + "..."
}

func abs64(n int64) int64 {
	if n < 0 {
		return -n
	}
	return n
}

func absInt(n int) int {
	if n < 0 {
		return -n
	}
	return n
}
