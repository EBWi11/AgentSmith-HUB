package rules_engine

// mask no longer goes through Go's Regexp.ReplaceAllString. The pattern is a
// Rust-engine regex, and the replacement is spliced from match positions because
// that engine has no replace API. Replacements that use Go's "$" expansion keep
// a Go regexp compiled at parse time and are untouched.
//
// These tests pin the splicing behaviour and the "$" boundary.

import (
	"regexp"
	"testing"

	rure "github.com/BurntSushi/rure-go"
)

func mustMask(t *testing.T, pattern, replacement string) Mask {
	t.Helper()
	compiled, err := rure.Compile(pattern)
	if err != nil {
		t.Fatalf("compile %q: %v", pattern, err)
	}
	return Mask{Pattern: compiled, Replacement: replacement}
}

func TestMaskReplaceLiteral(t *testing.T) {
	mask := mustMask(t, `\b(?:[0-9]{1,3}\.){3}[0-9]{1,3}\b`, "[IP]")

	cases := []struct{ in, want string }{
		{"from 10.0.0.1 port 22", "from [IP] port 22"},
		{"10.0.0.1", "[IP]"},
		{"10.0.0.1 and 172.16.0.2", "[IP] and [IP]"},
		{"no address here", "no address here"},
		{"", ""},
		{"1.2.3.4:5.6.7.8", "[IP]:[IP]"},
	}
	for _, tc := range cases {
		if got := maskReplace(mask, tc.in); got != tc.want {
			t.Fatalf("maskReplace(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

// Splice output must equal the Go implementation for plain literals.
func TestMaskReplaceMatchesGoForLiteralReplacement(t *testing.T) {
	pattern := `\b(?:[0-9]{1,3}\.){3}[0-9]{1,3}\b`
	mask := mustMask(t, pattern, "[IP]")
	goPattern := regexp.MustCompile(pattern)

	inputs := []string{
		"Failed password for root from 10.0.0.1 port 22 ssh2",
		"rhost=210.14.28.60 user=root",
		"",
		"nothing to mask",
		"1.1.1.1 2.2.2.2 3.3.3.3",
		"ip=10.0.0.1.",
	}
	for _, in := range inputs {
		want := goPattern.ReplaceAllString(in, "[IP]")
		if got := maskReplace(mask, in); got != want {
			t.Fatalf("input %q: rure=%q go=%q", in, got, want)
		}
	}
}

// A "$" replacement keeps the original Go semantics, including capture groups.
func TestMaskReplacePreservesDollarExpansion(t *testing.T) {
	pattern := `(\d+)\.(\d+)`
	compiled, err := rure.Compile(pattern)
	if err != nil {
		t.Fatal(err)
	}
	goPattern := regexp.MustCompile(pattern)

	for _, replacement := range []string{"$1.$2", "${1}-${2}", "x$$y", "$1"} {
		mask := Mask{Pattern: compiled, Replacement: replacement}
		for _, in := range []string{"10.20 and 30.40", "no digits"} {
			want := goPattern.ReplaceAllString(in, replacement)
			if got := maskReplace(mask, in); got != want {
				t.Fatalf("replacement %q input %q: got %q want %q", replacement, in, got, want)
			}
		}
	}
}
