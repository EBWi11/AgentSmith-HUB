package common

// The replacement expander must agree with Go's Regexp.Expand, because mask and
// regexReplace previously used it. Enumerating templates against the Go
// implementation is the only way to be sure the port is faithful.

import (
	"regexp"
	"testing"

	rure "github.com/BurntSushi/rure-go"
)

func TestExpandReplacementMatchesGoExpand(t *testing.T) {
	type testCase struct {
		pattern string
		input   string
	}

	patterns := []testCase{
		{`(\d+)\.(\d+)`, "10.20"},
		{`(?P<num>\d+)\.(?P<suffix>\d+)`, "10.20"},
		{`(\d+)`, "123"},
		{`([a-z])([A-Z])?`, "a"},
		{`x(y)?`, "x"},
	}

	templates := []string{
		"plain",
		"$1",
		"${1}",
		"$2",
		"$3", // out of range
		"${3}",
		"$num",
		"${num}",
		"$suffix",
		"$unknown",
		"${unknown}",
		"$$",
		"$$1",
		"a$1b",
		"$",
		"end$",
		"$1x", // longest name wins -> group "1x" does not exist
		"${1}x",
		"$1$2",
		"${1}${2}",
		"${1", // unterminated
		"${1}x${2}",
		"-${num}-",
		"$0",
	}

	for _, pc := range patterns {
		goRe, err := regexp.Compile(pc.pattern)
		if err != nil {
			t.Fatalf("go compile %q: %v", pc.pattern, err)
		}
		rureRe, err := rure.Compile(pc.pattern)
		if err != nil {
			t.Fatalf("rure compile %q: %v", pc.pattern, err)
		}

		for _, template := range templates {
			locs := goRe.FindStringSubmatchIndex(pc.input)
			if locs == nil {
				continue
			}
			want := string(goRe.ExpandString(nil, template, pc.input, locs))

			caps := rureRe.NewCaptures()
			if !rureRe.Captures(caps, pc.input) {
				t.Fatalf("%q: rure found no match", pc.pattern)
			}
			got := string(ExpandReplacement(nil, template, pc.input, caps))

			if got != want {
				t.Fatalf("pattern=%q input=%q template=%q: got %q want %q",
					pc.pattern, pc.input, template, got, want)
			}
		}
	}
}

func TestReplaceAllMatchesGoReplaceAllString(t *testing.T) {
	cases := []struct {
		pattern, input, repl string
	}{
		{`\b(?:[0-9]{1,3}\.){3}[0-9]{1,3}\b`, "from 10.0.0.1 port 22", "[IP]"},
		{`\b(?:[0-9]{1,3}\.){3}[0-9]{1,3}\b`, "10.0.0.1 and 172.16.0.2", "[IP]"},
		{`(\d+)\.(\d+)`, "10.20 and 30.40", "$2.$1"},
		{`(\d+)`, "no digits here", "X"},
		{`o`, "foo boo", "0"},
		{`\s+`, "a  b   c", "_"},
	}

	for _, tc := range cases {
		goRe := regexp.MustCompile(tc.pattern)
		rureRe, err := rure.Compile(tc.pattern)
		if err != nil {
			t.Fatalf("rure compile %q: %v", tc.pattern, err)
		}
		want := goRe.ReplaceAllString(tc.input, tc.repl)
		got := ReplaceAll(rureRe, tc.input, tc.repl)
		if got != want {
			t.Fatalf("pattern=%q input=%q repl=%q: got %q want %q", tc.pattern, tc.input, tc.repl, got, want)
		}
	}
}
