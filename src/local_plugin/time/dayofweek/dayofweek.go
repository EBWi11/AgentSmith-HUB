package dayofweek

import (
	"fmt"
	"time"

	timeutil "AgentSmith-HUB/local_plugin/time"
)

// Eval returns day of week (0=Sunday) of provided timestamp or current time.
// Args: optional timestamp(int64 seconds). If omitted uses now.
func Eval(args ...interface{}) (interface{}, bool, error) {
	var t time.Time
	if len(args) == 0 {
		t = time.Now()
	} else {
		ts, ok := timeutil.IntegerSeconds(args[0])
		if !ok {
			return nil, false, fmt.Errorf("timestamp must be whole Unix seconds")
		}
		t = time.Unix(ts, 0)
	}
	return int(t.Weekday()), true, nil
}
