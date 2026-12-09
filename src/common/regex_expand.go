package common

// Go-compatible replacement expansion over a Rust-engine match.
//
// rure-go exposes no ReplaceAll, but it does expose per-match capture offsets,
// which is all the expansion needs. Keeping this in one place lets mask and the
// regex plugins share a single engine and a single set of replacement rules.

import (
	"strconv"
	"strings"

	rure "github.com/BurntSushi/rure-go"
)

// ExpandReplacement appends repl to dst, substituting "$" references against the
// current match. The rules match Go's Regexp.Expand:
//
//	$$        a literal dollar
//	$1 ${1}   capture group 1
//	$name     group by name, with the longest valid name winning
//	${name}   group by name up to the closing brace
//	$         on its own, or "$" followed by no valid name, is literal
//
// A group that did not participate, or a name that does not exist, expands to
// nothing.
func ExpandReplacement(dst []byte, repl, text string, caps *rure.Captures) []byte {
	for i := 0; i < len(repl); {
		if repl[i] != '$' {
			j := i
			for j < len(repl) && repl[j] != '$' {
				j++
			}
			dst = append(dst, repl[i:j]...)
			i = j
			continue
		}

		if i+1 < len(repl) && repl[i+1] == '$' {
			dst = append(dst, '$')
			i += 2
			continue
		}

		brace := false
		k := i + 1
		if k < len(repl) && repl[k] == '{' {
			brace = true
			k++
		}
		start := k
		for k < len(repl) && isGroupNameByte(repl[k]) {
			k++
		}
		if k == start {
			// "$" with no name at all.
			dst = append(dst, '$')
			i++
			continue
		}
		name := repl[start:k]
		if brace {
			if k >= len(repl) || repl[k] != '}' {
				// Unterminated reference: emit it verbatim.
				dst = append(dst, repl[i:k]...)
				i = k
				continue
			}
			k++
		}
		dst = appendReferencedGroup(dst, name, text, caps)
		i = k
	}
	return dst
}

// ReplaceAll expands repl against every non-overlapping match of re in text.
//
// A replacement with no "$" is a plain substitution, so it is spliced from match
// positions and never materialises a captures object. Captures cost a C
// allocation plus a finalizer per call, which would dominate the common case.
func ReplaceAll(re *rure.Regex, text, repl string) string {
	if re == nil {
		return text
	}
	if strings.IndexByte(repl, '$') < 0 {
		return replaceAllLiteral(re, text, repl)
	}

	iter := re.Iter(text)
	caps := re.NewCaptures()
	var dst []byte
	prev := 0
	matched := false
	for iter.Next(caps) {
		start, end := iter.Match()
		if start < prev || end < start || end > len(text) {
			continue
		}
		matched = true
		dst = append(dst, text[prev:start]...)
		dst = ExpandReplacement(dst, repl, text, caps)
		prev = end
	}
	if !matched {
		return text
	}
	return string(append(dst, text[prev:]...))
}

func replaceAllLiteral(re *rure.Regex, text, repl string) string {
	matches := re.FindAll(text)
	if len(matches) == 0 {
		return text
	}
	var dst []byte
	prev := 0
	for i := 0; i+1 < len(matches); i += 2 {
		start, end := matches[i], matches[i+1]
		if start < prev || end < start || end > len(text) {
			continue
		}
		dst = append(dst, text[prev:start]...)
		dst = append(dst, repl...)
		prev = end
	}
	return string(append(dst, text[prev:]...))
}

func isGroupNameByte(c byte) bool {
	return c == '_' || (c >= '0' && c <= '9') || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

func appendReferencedGroup(dst []byte, name, text string, caps *rure.Captures) []byte {
	if numeric, err := strconv.Atoi(name); err == nil {
		if start, end, ok := caps.Group(numeric); ok {
			return append(dst, text[start:end]...)
		}
		return dst
	}
	if start, end, ok := caps.GroupName(name); ok {
		return append(dst, text[start:end]...)
	}
	return dst
}
