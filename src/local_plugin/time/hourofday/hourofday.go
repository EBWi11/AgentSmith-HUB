package hourofday

import (
	"fmt"
	"time"

	timeutil "AgentSmith-HUB/local_plugin/time"
)

// Eval returns hour of day (0-23).
// Args: optional timestamp(int64 sec).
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
	return t.Hour(), true, nil
}
