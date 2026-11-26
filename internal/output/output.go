package output

import (
	"fmt"
	"io"
	"os"
	"strings"
	"unicode/utf8"

	"mytool/internal/diff"
	"mytool/internal/parser"
	"mytool/internal/runner"
)

const (
	ansiReset   = "\033[0m"
	ansiDim     = "\033[2m"
	ansiRed     = "\033[31m"
	ansiGreen   = "\033[32m"
	ansiYellow  = "\033[33m"
	ansiCyan    = "\033[36m"
	ansiMagenta = "\033[35m"

	maxTitleWidth = 36
)

// Options controls output formatting.
type Options struct {
	Color bool
}

// SupportsColor reports whether f is an interactive terminal and NO_COLOR is unset.
func SupportsColor(f *os.File) bool {
	if _, noColor := os.LookupEnv("NO_COLOR"); noColor {
		return false
	}
	fi, err := f.Stat()
	if err != nil {
		return false
	}
	return fi.Mode()&os.ModeCharDevice != 0
}

// WriteReport prints the calibrated baseline, differing cases, and a match summary.
func WriteReport(w io.Writer, report diff.Report, opts Options) error {
	if err := writeBaseline(w, report, opts); err != nil {
		return err
	}

	// If baseline failed, show all results without diff filtering.
	if report.Baseline == nil {
		if _, err := fmt.Fprintln(w); err != nil {
			return err
		}
		results := make([]runner.Result, len(report.Findings))
		for i, f := range report.Findings {
			results[i] = f.Result
		}
		return WriteTable(w, results, opts)
	}

	if len(report.Findings) == 0 {
		summary := formatMatchSummary(report)
		line := "No differences found."
		if summary != "" {
			line = fmt.Sprintf("No differences found (%s).", summary)
		}
		if opts.Color {
			line = ansiDim + line + ansiReset
		}
		_, err := fmt.Fprintf(w, "\n%s\n", line)
		return err
	}

	if _, err := fmt.Fprintln(w); err != nil {
		return err
	}

	titles := make([]string, len(report.Findings))
	diffs := make([]string, len(report.Findings))
	titleWidth := len("TITLE")
	diffWidth := len("DIFF")

	for i, f := range report.Findings {
		t := truncateRunes(f.Result.Title, maxTitleWidth)
		titles[i] = t
		if n := utf8.RuneCountInString(t); n > titleWidth {
			titleWidth = n
		}

		d := strings.Join(f.Reasons, ", ")
		diffs[i] = d
		if n := utf8.RuneCountInString(d); n > diffWidth {
			diffWidth = n
		}
	}

	header := fmt.Sprintf("%-6s  %10s  %-7s  %s  %s  %s",
		"STATUS", "SIZE", "METHOD", padRight("TITLE", titleWidth), padRight("DIFF", diffWidth), "REQUEST")
	if opts.Color {
		header = ansiDim + header + ansiReset
	}
	if _, err := fmt.Fprintln(w, header); err != nil {
		return err
	}

	for i, f := range report.Findings {
		r := f.Result
		statusCell := formatStatus(r.StatusCode, r.Err, opts.Color)
		sizeCell := formatSize(r.StatusCode, r.Size, r.Err)
		methodCell := fmt.Sprintf("%-7s", r.Case.Method)
		titleCell := formatTitle(titles[i], titleWidth, opts.Color)
		diffCell := formatDiff(diffs[i], diffWidth, r.Err != nil, opts.Color)
		reqCell := formatRequest(r.Case, r.Err, opts.Color)

		if _, err := fmt.Fprintf(w, "%s  %s  %s  %s  %s  %s\n",
			statusCell, sizeCell, methodCell, titleCell, diffCell, reqCell); err != nil {
			return err
		}
	}

	if summary := formatMatchSummary(report); summary != "" {
		if opts.Color {
			summary = ansiDim + summary + ansiReset
		}
		if _, err := fmt.Fprintf(w, "\n%s\n", summary); err != nil {
			return err
		}
	}

	return nil
}

// WriteTable writes request results as an aligned table without diff filtering.
func WriteTable(w io.Writer, results []runner.Result, opts Options) error {
	titles := make([]string, len(results))
	titleWidth := len("TITLE")
	for i, r := range results {
		t := truncateRunes(r.Title, maxTitleWidth)
		titles[i] = t
		if n := utf8.RuneCountInString(t); n > titleWidth {
			titleWidth = n
		}
	}

	header := fmt.Sprintf("%-6s  %10s  %-7s  %s  %s", "STATUS", "SIZE", "METHOD", padRight("TITLE", titleWidth), "REQUEST")
	if opts.Color {
		header = ansiDim + header + ansiReset
	}
	if _, err := fmt.Fprintln(w, header); err != nil {
		return err
	}

	for i, r := range results {
		statusCell := formatStatus(r.StatusCode, r.Err, opts.Color)
		sizeCell := formatSize(r.StatusCode, r.Size, r.Err)
		methodCell := fmt.Sprintf("%-7s", r.Case.Method)
		titleCell := formatTitle(titles[i], titleWidth, opts.Color)
		reqCell := formatRequest(r.Case, r.Err, opts.Color)

		if _, err := fmt.Fprintf(w, "%s  %s  %s  %s  %s\n", statusCell, sizeCell, methodCell, titleCell, reqCell); err != nil {
			return err
		}
	}

	return nil
}

func writeBaseline(w io.Writer, report diff.Report, opts Options) error {
	label := "BASELINE"
	if opts.Color {
		label = ansiDim + label + ansiReset
	}

	p := report.BaselineProbe
	if report.Baseline == nil {
		status := "ERR"
		if opts.Color {
			status = ansiRed + status + ansiReset
		}
		errText := fmt.Sprintf("(%v)", p.Err)
		if opts.Color {
			errText = ansiRed + errText + ansiReset
		}
		_, err := fmt.Fprintf(w, "%s  %s  %s  %s  %s\n", label, status, p.Case.Method, p.Case.URL, errText)
		return err
	}

	status := formatStatusCompact(p.StatusCode, opts.Color)
	parts := []string{
		label,
		status,
		fmt.Sprintf("%d B", p.Size),
		p.Case.Method,
	}
	if p.Title != "" {
		parts = append(parts, fmt.Sprintf("%q", truncateRunes(p.Title, maxTitleWidth)))
	}
	parts = append(parts, p.Case.URL)
	if p.Location != "" {
		parts = append(parts, "-> "+truncateRunes(p.Location, 40))
	} else if p.FinalURL != "" {
		parts = append(parts, "-> "+truncateRunes(p.FinalURL, 40))
	}
	if report.Baseline.BaselineIsNotFound {
		note := "(matches not-found)"
		if opts.Color {
			note = ansiYellow + note + ansiReset
		}
		parts = append(parts, note)
	}

	_, err := fmt.Fprintln(w, strings.Join(parts, "  "))
	return err
}

func formatMatchSummary(report diff.Report) string {
	var parts []string
	if report.MatchedBaseline > 0 {
		parts = append(parts, fmt.Sprintf("%d matched baseline", report.MatchedBaseline))
	}
	if report.MatchedNotFound > 0 {
		if report.Baseline != nil && report.Baseline.NotFound != nil {
			nf := report.Baseline.NotFound
			parts = append(parts, fmt.Sprintf("%d matched not-found (%d, %d B)", report.MatchedNotFound, nf.StatusCode, nf.Size))
		} else {
			parts = append(parts, fmt.Sprintf("%d matched not-found", report.MatchedNotFound))
		}
	}
	return strings.Join(parts, ", ")
}

func formatStatus(code int, err error, color bool) string {
	var text, codeColor string
	if code == 0 && err != nil {
		text = fmt.Sprintf("%-6s", "ERR")
		codeColor = ansiRed
	} else {
		text = fmt.Sprintf("%-6d", code)
		codeColor = statusColor(code)
	}

	if color && codeColor != "" {
		return codeColor + text + ansiReset
	}
	return text
}

func formatStatusCompact(code int, color bool) string {
	text := fmt.Sprintf("%d", code)
	if color {
		if c := statusColor(code); c != "" {
			return c + text + ansiReset
		}
	}
	return text
}

func statusColor(code int) string {
	switch {
	case code >= 200 && code < 300:
		return ansiGreen
	case code >= 300 && code < 400:
		return ansiCyan
	case code >= 400 && code < 500:
		return ansiYellow
	case code >= 500:
		return ansiRed
	default:
		return ""
	}
}

func formatSize(code int, size int64, err error) string {
	if code == 0 && err != nil {
		return fmt.Sprintf("%10s", "-")
	}
	return fmt.Sprintf("%8d B", size)
}

func formatTitle(title string, width int, color bool) string {
	if title == "" {
		padded := padRight("-", width)
		if color {
			return ansiDim + padded + ansiReset
		}
		return padded
	}
	return padRight(title, width)
}

func formatDiff(text string, width int, isErr, color bool) string {
	padded := padRight(text, width)
	if !color {
		return padded
	}
	if isErr {
		return ansiRed + padded + ansiReset
	}
	return ansiMagenta + padded + ansiReset
}

func truncateRunes(s string, max int) string {
	if s == "" || max < 4 {
		return s
	}
	runes := []rune(s)
	if len(runes) <= max {
		return s
	}
	return string(runes[:max-3]) + "..."
}

func padRight(s string, width int) string {
	n := utf8.RuneCountInString(s)
	if n >= width {
		return s
	}
	return s + strings.Repeat(" ", width-n)
}

func formatRequest(c parser.Case, err error, color bool) string {
	var b strings.Builder
	b.WriteString(c.URL)

	if len(c.Headers) > 0 {
		headers := formatHeaders(c.Headers)
		b.WriteString("  ")
		if color {
			b.WriteString(ansiDim)
			b.WriteString(headers)
			b.WriteString(ansiReset)
		} else {
			b.WriteString(headers)
		}
	}

	if err != nil {
		errText := fmt.Sprintf("(%v)", err)
		b.WriteString("  ")
		if color {
			b.WriteString(ansiRed)
			b.WriteString(errText)
			b.WriteString(ansiReset)
		} else {
			b.WriteString(errText)
		}
	}

	return b.String()
}

func formatHeaders(headers []parser.Header) string {
	parts := make([]string, len(headers))
	for i, h := range headers {
		parts[i] = h.Key + ": " + h.Value
	}
	return "[" + strings.Join(parts, ", ") + "]"
}
