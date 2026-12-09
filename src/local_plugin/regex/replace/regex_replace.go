package replace

import (
	"fmt"
	"sync/atomic"

	rure "github.com/BurntSushi/rure-go"

	"AgentSmith-HUB/common"
)

// Most calls use the same rule literal. Retain one compiled pattern so
// event-supplied patterns cannot grow the cache.
var lastPattern atomic.Pointer[rure.Regex]

// Eval replaces text matching a regular expression pattern with a replacement string.
// Supports capture group references in replacement (e.g., $1, $2).
// Args: input string, regex pattern, replacement string.
func Eval(args ...interface{}) (interface{}, bool, error) {
	if len(args) != 3 {
		return nil, false, fmt.Errorf("regexReplace requires 3 arguments: input, pattern, replacement")
	}

	input, ok1 := args[0].(string)
	pattern, ok2 := args[1].(string)
	replacement, ok3 := args[2].(string)

	if !ok1 || !ok2 || !ok3 {
		return nil, false, fmt.Errorf("all arguments must be strings")
	}

	regex := lastPattern.Load()
	if regex == nil || regex.String() != pattern {
		compiled, err := rure.Compile(pattern)
		if err != nil {
			return nil, false, fmt.Errorf("invalid regex pattern: %v", err)
		}
		regex = compiled
		lastPattern.Store(regex)
	}

	return common.ReplaceAll(regex, input, replacement), true, nil
}
