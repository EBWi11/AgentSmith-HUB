package timeutil

import "math"

// IntegerSeconds accepts rule integer literals and integral JSON numbers
// without rounding fractional values or overflowing int64.
func IntegerSeconds(value interface{}) (int64, bool) {
	switch offset := value.(type) {
	case int:
		return int64(offset), true
	case int64:
		return offset, true
	case float64:
		if offset >= math.MinInt64 && offset < -float64(math.MinInt64) && math.Trunc(offset) == offset {
			return int64(offset), true
		}
	}
	return 0, false
}
