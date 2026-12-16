package plugin

import "testing"

func TestYaegiLoopClosuresAndEmbeddedTime(t *testing.T) {
	const source = `package plugin
import (
	"encoding/json"
	"time"
)
type Stamp struct { time.Time }
func Eval() (interface{}, bool, error) {
	var callbacks []func() int
	for i := 0; i < 3; i++ {
		callbacks = append(callbacks, func() int { return i })
	}
	data, err := json.Marshal(Stamp{})
	return string(data), callbacks[0]() == 0 && callbacks[1]() == 1 && callbacks[2]() == 2, err
}`
	p, err := NewTestPlugin("", source, "yaegi_compat", YAEGI_PLUGIN)
	if err != nil {
		t.Fatal(err)
	}
	got, ok, err := p.FuncEvalOther()
	if err != nil || !ok || got != `"0001-01-01T00:00:00Z"` {
		t.Fatalf("unexpected Eval result: value=%v ok=%v err=%v", got, ok, err)
	}
}
