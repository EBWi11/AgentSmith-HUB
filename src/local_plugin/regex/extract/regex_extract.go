package extract

import (
	"fmt"
	"sync/atomic"

	rure "github.com/BurntSushi/rure-go"
)

// cachedRegex keeps the capture-group answer with the compiled pattern.
// CaptureNames crosses into the regex engine, so it is resolved once per
// pattern instead of once per event.
type cachedRegex struct {
	re       *rure.Regex
	captures bool
}

// Most calls use the same rule literal. Retain one compiled pattern so
// event-supplied patterns cannot grow the cache.
var lastPattern atomic.Pointer[cachedRegex]

// Eval extracts text using a regular expression pattern.
// Returns the first match if no capture groups, or an array of capture groups.
// Args: input string, regex pattern.
func Eval(args ...interface{}) (interface{}, bool, error) {
	if len(args) != 2 {
		return nil, false, fmt.Errorf("regexExtract requires 2 arguments: input, pattern")
	}

	input, ok1 := args[0].(string)
	pattern, ok2 := args[1].(string)

	if !ok1 || !ok2 {
		return nil, false, fmt.Errorf("both arguments must be strings")
	}

	cached := lastPattern.Load()
	if cached == nil || cached.re.String() != pattern {
		compiled, err := rure.Compile(pattern)
		if err != nil {
			return nil, false, fmt.Errorf("invalid regex pattern: %v", err)
		}
		cached = &cachedRegex{re: compiled, captures: len(compiled.CaptureNames()) > 1}
		lastPattern.Store(cached)
	}

	// Without capture groups the match can be located without materialising a
	// captures object, which is one C allocation per call.
	if !cached.captures {
		start, end, ok := cached.re.Find(input)
		if !ok {
			return nil, false, nil
		}
		return input[start:end], true, nil
	}

	caps := cached.re.NewCaptures()
	if !cached.re.Captures(caps, input) {
		return nil, false, nil
	}
	// Group 0 is the whole match; return the rest, with "" for a group that did
	// not participate, matching the previous implementation.
	groups := make([]string, 0, caps.Len()-1)
	for i := 1; i < caps.Len(); i++ {
		start, end, ok := caps.Group(i)
		if !ok {
			groups = append(groups, "")
			continue
		}
		groups = append(groups, input[start:end])
	}
	return groups, true, nil
}
