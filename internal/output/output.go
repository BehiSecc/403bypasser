package output

import (
	"fmt"
	"io"
	"os"
	"strings"

	"mytool/internal/parser"
	"mytool/internal/runner"
)

const (
	ansiReset  = "\033[0m"
	ansiDim    = "\033[2m"
	ansiRed    = "\033[31m"
	ansiGreen  = "\033[32m"
	ansiYellow = "\033[33m"
	ansiCyan   = "\033[36m"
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

// WriteTable writes request results as an aligned table to w.
func WriteTable(w io.Writer, results []runner.Result, opts Options) error {
	header := fmt.Sprintf("%-6s  %10s  %-7s  %s", "STATUS", "SIZE", "METHOD", "REQUEST")
	if opts.Color {
		header = ansiDim + header + ansiReset
	}
	if _, err := fmt.Fprintln(w, header); err != nil {
		return err
	}

	for _, r := range results {
		statusCell := formatStatus(r.StatusCode, r.Err, opts.Color)
		sizeCell := formatSize(r.StatusCode, r.Size, r.Err)
		methodCell := fmt.Sprintf("%-7s", r.Case.Method)
		reqCell := formatRequest(r.Case, r.Err, opts.Color)

		if _, err := fmt.Fprintf(w, "%s  %s  %s  %s\n", statusCell, sizeCell, methodCell, reqCell); err != nil {
			return err
		}
	}

	return nil
}

func formatStatus(code int, err error, color bool) string {
	var text, codeColor string
	if code == 0 && err != nil {
		text = fmt.Sprintf("%-6s", "ERR")
		codeColor = ansiRed
	} else {
		text = fmt.Sprintf("%-6d", code)
		switch {
		case code >= 200 && code < 300:
			codeColor = ansiGreen
		case code >= 300 && code < 400:
			codeColor = ansiCyan
		case code >= 400 && code < 500:
			codeColor = ansiYellow
		case code >= 500:
			codeColor = ansiRed
		}
	}

	if color && codeColor != "" {
		return codeColor + text + ansiReset
	}
	return text
}

func formatSize(code int, size int64, err error) string {
	if code == 0 && err != nil {
		return fmt.Sprintf("%10s", "-")
	}
	return fmt.Sprintf("%8d B", size)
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
