package parse_timestamp

import (
	"fmt"
	"math"
	"time"

	timeutil "AgentSmith-HUB/local_plugin/time"
)

// Eval parses text using a Go time layout and returns Unix seconds. A layout
// without a timezone is interpreted in UTC. An optional offset is in seconds.
func Eval(args ...interface{}) (interface{}, bool, error) {
	if len(args) < 2 || len(args) > 3 {
		return nil, false, fmt.Errorf("parseTimestamp requires text, layout, and an optional offset in seconds")
	}
	text, textOK := args[0].(string)
	layout, layoutOK := args[1].(string)
	if !textOK || !layoutOK || layout == "" {
		return nil, false, fmt.Errorf("parseTimestamp requires string text and a nonempty string layout")
	}
	parsed, err := time.Parse(layout, text)
	if err != nil {
		return nil, false, err
	}
	seconds := parsed.Unix()
	if len(args) == 2 {
		return seconds, true, nil
	}

	offset, ok := timeutil.IntegerSeconds(args[2])
	if !ok || (offset > 0 && seconds > math.MaxInt64-offset) || (offset < 0 && seconds < math.MinInt64-offset) {
		return nil, false, fmt.Errorf("parseTimestamp offset must be whole seconds within the Unix seconds range")
	}
	return seconds + offset, true, nil
}
