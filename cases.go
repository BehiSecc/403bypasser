package bypasser

import _ "embed"

// DefaultCases holds the built-in request cases from cases.txt.
//
//go:embed cases.txt
var DefaultCases string
