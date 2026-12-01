package parser

import (
	"reflect"
	"strings"
	"testing"
)

func TestParseValidCases(t *testing.T) {
	input := `
# comment line
   # indented comment

{base}/{path}test
{base}/{path} -H "Myheader: value"
{base}/{path} -H "X-One: 1" -H "X-Two: 2:3"
{base}/{path} | POST
{base}/{path}|put
{base}/{path} -H "X-Pipe: a | b" -H 'X-Single: quoted "text"' | PATCH
{base}/{path} | DELETE -H "X-Dup: first" -H "X-Dup: second"
{base}/ -H "X-Target: {base}/{path}" --header "X-Empty:" -H"X-Tight: ok" --header=X-Eq:yes
{base}/{path} -H "X-Escaped: say \"hi\" \\ bye"
`

	cases, err := Parse(strings.NewReader(input), "https://example.com/", "/api/v1")
	if err != nil {
		t.Fatalf("Parse() unexpected error: %v", err)
	}

	want := []Case{
		{
			Line:   5,
			Raw:    `{base}/{path}test`,
			Method: "GET",
			URL:    "https://example.com/api/v1test",
		},
		{
			Line:    6,
			Raw:     `{base}/{path} -H "Myheader: value"`,
			Method:  "GET",
			URL:     "https://example.com/api/v1",
			Headers: []Header{{Key: "Myheader", Value: "value"}},
		},
		{
			Line:   7,
			Raw:    `{base}/{path} -H "X-One: 1" -H "X-Two: 2:3"`,
			Method: "GET",
			URL:    "https://example.com/api/v1",
			Headers: []Header{
				{Key: "X-One", Value: "1"},
				{Key: "X-Two", Value: "2:3"},
			},
		},
		{
			Line:   8,
			Raw:    `{base}/{path} | POST`,
			Method: "POST",
			URL:    "https://example.com/api/v1",
		},
		{
			Line:   9,
			Raw:    `{base}/{path}|put`,
			Method: "PUT",
			URL:    "https://example.com/api/v1",
		},
		{
			Line:   10,
			Raw:    `{base}/{path} -H "X-Pipe: a | b" -H 'X-Single: quoted "text"' | PATCH`,
			Method: "PATCH",
			URL:    "https://example.com/api/v1",
			Headers: []Header{
				{Key: "X-Pipe", Value: "a | b"},
				{Key: "X-Single", Value: `quoted "text"`},
			},
		},
		{
			Line:   11,
			Raw:    `{base}/{path} | DELETE -H "X-Dup: first" -H "X-Dup: second"`,
			Method: "DELETE",
			URL:    "https://example.com/api/v1",
			Headers: []Header{
				{Key: "X-Dup", Value: "first"},
				{Key: "X-Dup", Value: "second"},
			},
		},
		{
			Line:   12,
			Raw:    `{base}/ -H "X-Target: {base}/{path}" --header "X-Empty:" -H"X-Tight: ok" --header=X-Eq:yes`,
			Method: "GET",
			URL:    "https://example.com/",
			Headers: []Header{
				{Key: "X-Target", Value: "https://example.com/api/v1"},
				{Key: "X-Empty", Value: ""},
				{Key: "X-Tight", Value: "ok"},
				{Key: "X-Eq", Value: "yes"},
			},
		},
		{
			Line:    13,
			Raw:     `{base}/{path} -H "X-Escaped: say \"hi\" \\ bye"`,
			Method:  "GET",
			URL:     "https://example.com/api/v1",
			Headers: []Header{{Key: "X-Escaped", Value: `say "hi" \ bye`}},
		},
	}

	if !reflect.DeepEqual(cases, want) {
		t.Fatalf("Parse() mismatch:\ngot:  %#v\nwant: %#v", cases, want)
	}
}

func TestParseEmptyPath(t *testing.T) {
	cases, err := Parse(strings.NewReader("{base}/{path}health\n{base}/{Path}\n{base}/{PATH}\n{base}/{path_hex}\n{base}/{path_hex2}\n"), "http://localhost:8080", "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	wantURLs := []string{
		"http://localhost:8080/health",
		"http://localhost:8080/",
		"http://localhost:8080/",
		"http://localhost:8080/",
		"http://localhost:8080/",
	}
	if len(cases) != len(wantURLs) {
		t.Fatalf("got %d cases, want %d", len(cases), len(wantURLs))
	}
	for i, want := range wantURLs {
		if cases[i].URL != want {
			t.Errorf("case %d URL = %q, want %q", i, cases[i].URL, want)
		}
	}
}

func TestParsePathMutationPlaceholders(t *testing.T) {
	input := strings.Join([]string{
		"{base}/{Path}",
		"{base}/{PATH}",
		"{base}/{path_hex}",
		"{base}/{path_hex2}",
	}, "\n")

	tests := []struct {
		name string
		path string
		want []string
	}{
		{
			name: "single segment",
			path: "/admin",
			want: []string{
				"https://example.com/Admin",
				"https://example.com/ADMIN",
				"https://example.com/%61dmin",
				"https://example.com/%2561dmin",
			},
		},
		{
			name: "multi segment with query",
			path: "/api/v1/admin?tab=users",
			want: []string{
				"https://example.com/api/v1/Admin?tab=users",
				"https://example.com/API/V1/ADMIN?tab=users",
				"https://example.com/api/v1/%61dmin?tab=users",
				"https://example.com/api/v1/%2561dmin?tab=users",
			},
		},
		{
			name: "capitalized input flips to lower",
			path: "/Admin/",
			want: []string{
				"https://example.com/admin/",
				"https://example.com/ADMIN/",
				"https://example.com/%41dmin/",
				"https://example.com/%2541dmin/",
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cases, err := Parse(strings.NewReader(input), "https://example.com", tc.path)
			if err != nil {
				t.Fatalf("Parse() error: %v", err)
			}
			for i, want := range tc.want {
				if cases[i].URL != want {
					t.Errorf("case %d URL = %q, want %q", i, cases[i].URL, want)
				}
			}
		})
	}
}

func TestParseBaseValidation(t *testing.T) {
	badBases := []string{
		"",
		"example.com",
		"ftp://example.com",
		"https://",
	}
	for _, base := range badBases {
		if _, err := Parse(strings.NewReader("{base}/{path}\n"), base, "test"); err == nil {
			t.Errorf("Parse(%q) expected error, got nil", base)
		}
	}
}

func TestParseErrors(t *testing.T) {
	tests := []struct {
		name    string
		line    string
		wantErr string
	}{
		{"unclosed double quote", `{base}/{path} -H "A: 1`, "unclosed quote"},
		{"unclosed single quote", `{base}/{path} -H 'A: 1`, "unclosed quote"},
		{"missing method", `{base}/{path} |`, "missing HTTP method"},
		{"duplicate method", `{base}/{path} | POST | PUT`, "duplicate HTTP method"},
		{"invalid method", `{base}/{path} | "BAD METHOD"`, "invalid HTTP method"},
		{"missing header arg", `{base}/{path} -H`, "missing header value"},
		{"header before pipe", `{base}/{path} -H | POST`, "missing header value"},
		{"header missing colon", `{base}/{path} -H "NoColon"`, "invalid header"},
		{"empty header name", `{base}/{path} -H ": value"`, "empty header name"},
		{"empty header string", `{base}/{path} -H ""`, "invalid header"},
		{"starts with pipe", `| POST`, "must start with a URL"},
		{"starts with header", `-H "A: 1"`, "must start with a URL"},
		{"unexpected token", `{base}/{path} extra`, "unexpected token"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Parse(strings.NewReader(tc.line+"\n"), "https://example.com", "api")
			if err == nil {
				t.Fatalf("expected error containing %q, got nil", tc.wantErr)
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("error %q does not contain %q", err.Error(), tc.wantErr)
			}
		})
	}
}
