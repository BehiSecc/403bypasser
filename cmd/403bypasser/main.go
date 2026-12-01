package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	bypasser "github.com/BehiSecc/403bypasser"
	"github.com/BehiSecc/403bypasser/internal/diff"
	"github.com/BehiSecc/403bypasser/internal/output"
	"github.com/BehiSecc/403bypasser/internal/parser"
	"github.com/BehiSecc/403bypasser/internal/runner"
)

type headerList []parser.Header

func (h *headerList) String() string {
	parts := make([]string, len(*h))
	for i, hdr := range *h {
		parts[i] = hdr.Key + ": " + hdr.Value
	}
	return strings.Join(parts, ", ")
}

func (h *headerList) Set(val string) error {
	hdr, err := parser.ParseHeader(val)
	if err != nil {
		return err
	}
	*h = append(*h, hdr)
	return nil
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	os.Exit(run(ctx, os.Args[1:], os.Stdout, os.Stderr, output.SupportsColor(os.Stdout)))
}

func run(ctx context.Context, args []string, stdout, stderr io.Writer, defaultColor bool) int {
	fs := flag.NewFlagSet("403bypasser", flag.ContinueOnError)
	fs.SetOutput(stderr)

	var (
		casesFile       string
		baseURL         string
		targetPath      string
		workers         int
		timeout         time.Duration
		followRedirects bool
		insecureTLS     bool
		noColor         bool
		globalHeaders   headerList
	)

	fs.StringVar(&casesFile, "c", "", "path to custom cases file (default: built-in)")
	fs.StringVar(&baseURL, "u", "", "base URL (alternative to positional <url>)")
	fs.StringVar(&targetPath, "p", "", "target path (alternative to positional <path>)")
	fs.Var(&globalHeaders, "H", `extra request header "Name: Value" (repeatable)`)
	fs.IntVar(&workers, "w", 10, "number of concurrent workers")
	fs.DurationVar(&timeout, "t", 10*time.Second, "per-request timeout")
	fs.BoolVar(&followRedirects, "follow", false, "follow HTTP redirects")
	fs.BoolVar(&insecureTLS, "k", false, "skip TLS certificate verification")
	fs.BoolVar(&noColor, "no-color", false, "disable colored output")

	fs.Usage = func() {
		fmt.Fprintln(stderr, "Usage: 403bypasser [flags] <url> <path>")
		fmt.Fprintln(stderr, "\nFlags:")
		fs.PrintDefaults()
	}

	if err := fs.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return 0
		}
		return 2
	}

	setFlags := make(map[string]bool)
	fs.Visit(func(f *flag.Flag) {
		setFlags[f.Name] = true
	})

	pos := fs.Args()
	idx := 0
	if !setFlags["u"] && idx < len(pos) {
		baseURL = pos[idx]
		idx++
	}
	if !setFlags["p"] && idx < len(pos) {
		targetPath = pos[idx]
		idx++
		setFlags["p"] = true
	}
	if idx < len(pos) {
		if strings.HasPrefix(pos[idx], "-") {
			fmt.Fprintf(stderr, "error: unexpected flag %q after positional arguments (place flags before <url> <path>)\n", pos[idx])
		} else {
			fmt.Fprintf(stderr, "error: unexpected extra argument %q\n", pos[idx])
		}
		fs.Usage()
		return 2
	}

	if baseURL == "" || !setFlags["p"] {
		fmt.Fprintln(stderr, "error: both <url> and <path> are required")
		fs.Usage()
		return 2
	}
	if workers < 1 {
		fmt.Fprintln(stderr, "error: -w must be at least 1")
		return 2
	}
	if timeout <= 0 {
		fmt.Fprintln(stderr, "error: -t must be greater than 0")
		return 2
	}

	var (
		cases []parser.Case
		err   error
	)
	if casesFile == "" {
		cases, err = parser.Parse(strings.NewReader(bypasser.DefaultCases), baseURL, targetPath)
	} else {
		cases, err = parser.ParseFile(casesFile, baseURL, targetPath)
	}
	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}

	if len(cases) == 0 {
		if casesFile == "" {
			fmt.Fprintln(stderr, "no built-in cases found")
		} else {
			fmt.Fprintf(stderr, "no cases found in %s\n", casesFile)
		}
		return 0
	}

	r := runner.New(runner.Options{
		Workers:         workers,
		Timeout:         timeout,
		FollowRedirects: followRedirects,
		InsecureTLS:     insecureTLS,
		Headers:         globalHeaders,
	})

	cal, err := r.Calibrate(ctx, baseURL, targetPath)
	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}

	results := r.Run(ctx, cases)
	report := diff.Analyze(cal, results)

	if err := output.WriteReport(stdout, report, output.Options{
		Color: defaultColor && !noColor,
	}); err != nil {
		fmt.Fprintf(stderr, "error writing output: %v\n", err)
		return 1
	}

	return 0
}
