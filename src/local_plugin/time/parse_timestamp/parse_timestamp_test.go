package parse_timestamp

import (
	"math"
	"testing"
	"time"
)

func TestEval(t *testing.T) {
	for _, tc := range []struct {
		name string
		args []interface{}
		want int64
	}{
		{"utc with offset", []interface{}{"2000 Jan  1 00:00:00", "2006 Jan _2 15:04:05", 3600}, 946688400},
		{"offset from JSON", []interface{}{"1970-01-01T00:00:01Z", time.RFC3339, float64(-2)}, -1},
		{"explicit zone", []interface{}{"1970-01-01T01:00:00+01:00", time.RFC3339}, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, ok, err := Eval(tc.args...)
			if err != nil || !ok || got != tc.want {
				t.Fatalf("Eval = (%v, %v, %v), want %d", got, ok, err, tc.want)
			}
		})
	}
}

func TestEvalRejectsInvalidInput(t *testing.T) {
	for _, args := range [][]interface{}{
		{"1970-01-01"},
		{"invalid", time.RFC3339},
		{"1970-01-01T00:00:00Z", ""},
		{"1970-01-01T00:00:00Z", time.RFC3339, 0.1},
		{"1970-01-01T00:00:01Z", time.RFC3339, int64(math.MaxInt64)},
	} {
		if value, ok, err := Eval(args...); value != nil || ok || err == nil {
			t.Fatalf("Eval(%v) = (%v, %v, %v), want error", args, value, ok, err)
		}
	}
}
