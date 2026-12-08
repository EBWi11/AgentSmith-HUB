package extract

import (
	"reflect"
	"testing"
)

func TestEvalCachesWithoutChangingPatternBehavior(t *testing.T) {
	for _, tc := range []struct {
		pattern string
		want    interface{}
	}{
		{`[0-9]+`, "42"},
		{`[0-9]+`, "42"},
		{`([a-z]+)-([0-9]+)`, []string{"uid", "42"}},
		{`[0-9]+`, "42"},
	} {
		value, ok, err := Eval("uid-42", tc.pattern)
		if err != nil || !ok || !reflect.DeepEqual(value, tc.want) {
			t.Fatalf("Eval(%q) = (%v, %v, %v), want %v", tc.pattern, value, ok, err, tc.want)
		}
	}
	if _, ok, err := Eval("uid-42", "["); ok || err == nil {
		t.Fatal("switching to an invalid pattern should return an error")
	}
	if _, ok, err := Eval("uid-42", `^nomatch$`); ok || err != nil {
		t.Fatal("a valid non-matching pattern should yield no value")
	}
}
