package rules_engine

// Condition expressions evaluated over operands of mixed kinds.
//
// `<checklist condition="...">` builds a small expression over three operands.
// AND and OR share one precedence level and associate to the left, which is the
// opposite of most languages, so the truth table pins both the operators and
// that associativity.
//
// Every case states its own expectation as plain Go so the two evaluations are
// independent: the engine parses the XML expression, the test evaluates Go.
// The truth table uses three checks because a bare operand's kind cannot change
// the boolean algebra; mixed kinds are covered separately below.

import (
	"fmt"
	"testing"
)

func TestConditionExpressionTruthTable(t *testing.T) {
	const ruleset = `<root type="DETECTION"><rule id="r"><checklist condition="%s">` +
		`<check id="a" type="EQU" field="a">1</check>` +
		`<check id="b" type="EQU" field="b">1</check>` +
		`<check id="c" type="EQU" field="c">1</check>` +
		`</checklist></rule></root>`

	cases := []struct {
		expr string
		want func(a, b, c bool) bool
	}{
		{"a", func(a, b, c bool) bool { return a }},
		{"(a)", func(a, b, c bool) bool { return a }},
		{"((a))", func(a, b, c bool) bool { return a }},
		{"not a", func(a, b, c bool) bool { return !a }},
		{"not not a", func(a, b, c bool) bool { return a }},
		{"a and b", func(a, b, c bool) bool { return a && b }},
		{"a or b", func(a, b, c bool) bool { return a || b }},
		{"a and a", func(a, b, c bool) bool { return a }},
		{"not (a or b)", func(a, b, c bool) bool { return !(a || b) }},
		{"not (a and b)", func(a, b, c bool) bool { return !(a && b) }},
		{"not a and b", func(a, b, c bool) bool { return !a && b }},
		{"a and not b", func(a, b, c bool) bool { return a && !b }},
		{"a or not b", func(a, b, c bool) bool { return a || !b }},
		// Equal precedence, left associative: parsed as ((a or b) and c).
		{"a or b and c", func(a, b, c bool) bool { return (a || b) && c }},
		{"a and b or c", func(a, b, c bool) bool { return (a && b) || c }},
		{"a or b or c", func(a, b, c bool) bool { return a || b || c }},
		{"a and b and c", func(a, b, c bool) bool { return a && b && c }},
		{"a and (b or c)", func(a, b, c bool) bool { return a && (b || c) }},
		{"(a or b) and not c", func(a, b, c bool) bool { return (a || b) && !c }},
		{"a and not (b or c)", func(a, b, c bool) bool { return a && !(b || c) }},
		{"not (a and b) or c", func(a, b, c bool) bool { return !(a && b) || c }},
		{"(a and b) or (c and a)", func(a, b, c bool) bool { return (a && b) || (c && a) }},
		{"not ((a or b) and c)", func(a, b, c bool) bool { return !((a || b) && c) }},
	}

	for _, tc := range cases {
		t.Run(tc.expr, func(t *testing.T) {
			rs := buildRulesetFromXML(t, fmt.Sprintf(ruleset, tc.expr))
			for i := 0; i < 8; i++ {
				a, b, c := i&1 != 0, i&2 != 0, i&4 != 0
				data := map[string]any{"a": boolText(a), "b": boolText(b), "c": boolText(c)}
				want := tc.want(a, b, c)
				got := len(rs.EngineCheck(data)) > 0
				if got != want {
					t.Fatalf("a=%t b=%t c=%t: got %t, want %t", a, b, c, got, want)
				}
			}
		})
	}
}

// One condition may combine a check, an inline threshold and a bound iterator.
// The three operand kinds occupy consecutive slots of the result slice, so this
// guards the slot order the indexed evaluator relies on.
func TestMixedOperandKindsInOneCondition(t *testing.T) {
	// 'rate' counts per actor with value 1: false on an actor's first event,
	// true on the second, then it resets.
	build := func(condition string) *Ruleset {
		return buildThresholdRuleset(t, `<root type="DETECTION"><rule id="r"><checklist condition="`+condition+`">
			<check id="flag" type="EQU" field="flag">true</check>
			<threshold id="rate" group_by="actor" range="60s" local_cache="true">1</threshold>
			<iterator type="ANY" field="items" variable="it"><check id="item" type="EQU" field="it">ok</check></iterator>
		</checklist></rule></root>`)
	}
	flagText := func(v bool) string {
		if v {
			return "true"
		}
		return "false"
	}
	items := func(v bool) []any {
		if v {
			return []any{"no", "ok"}
		}
		return []any{"no"}
	}

	cases := []struct {
		condition string
		want      func(flag, item, rate bool) bool
	}{
		{"item", func(flag, item, rate bool) bool { return item }},
		{"item and flag", func(flag, item, rate bool) bool { return item && flag }},
		{"item or flag", func(flag, item, rate bool) bool { return item || flag }},
		{"item and not flag", func(flag, item, rate bool) bool { return item && !flag }},
		{"item or rate", func(flag, item, rate bool) bool { return item || rate }},
		{"item and rate", func(flag, item, rate bool) bool { return item && rate }},
		{"item and (flag or rate)", func(flag, item, rate bool) bool { return item && (flag || rate) }},
		{"(flag or rate) and item", func(flag, item, rate bool) bool { return (flag || rate) && item }},
		{"not item or rate", func(flag, item, rate bool) bool { return !item || rate }},
	}

	for _, tc := range cases {
		t.Run(tc.condition, func(t *testing.T) {
			rs := build(tc.condition)
			for _, flag := range []bool{false, true} {
				for _, item := range []bool{false, true} {
					// A private actor keeps the rate counter to this combination.
					actor := fmt.Sprintf("actor-%t-%t", flag, item)
					event := map[string]any{"actor": actor, "flag": flagText(flag), "items": items(item)}
					for _, rate := range []bool{false, true} {
						want := tc.want(flag, item, rate)
						got := len(rs.EngineCheck(event)) > 0
						if got != want {
							t.Fatalf("flag=%t item=%t rate=%t: got %t, want %t", flag, item, rate, got, want)
						}
					}
				}
			}
		})
	}
}

// Each operand kind keeps working when it is the only operand.
func TestSingleOperandConditions(t *testing.T) {
	cases := []struct {
		name string
		body string
		cond string
		hit  map[string]any
		miss map[string]any
	}{
		{
			name: "check",
			body: `<check id="x" type="EQU" field="k">1</check>`,
			cond: "x",
			hit:  map[string]any{"k": "1"},
			miss: map[string]any{"k": "0"},
		},
		{
			name: "iterator",
			body: `<iterator type="ANY" field="items" variable="it"><check id="x" type="EQU" field="it">ok</check></iterator>`,
			cond: "x",
			hit:  map[string]any{"items": []any{"no", "ok"}},
			miss: map[string]any{"items": []any{"no"}},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rs := buildRulesetFromXML(t, `<root type="DETECTION"><rule id="r"><checklist condition="`+
				tc.cond+`">`+tc.body+`</checklist></rule></root>`)
			if got := len(rs.EngineCheck(tc.hit)); got != 1 {
				t.Errorf("hit case: %d results", got)
			}
			if got := len(rs.EngineCheck(tc.miss)); got != 0 {
				t.Errorf("miss case: %d results", got)
			}
		})
	}
}

// A negated operand still counts its side effect: the check runs, the result is
// inverted, and a threshold inside the same condition still accumulates.
func TestNegatedOperandStillEvaluates(t *testing.T) {
	rs := buildThresholdRuleset(t, `<root type="DETECTION"><rule id="r">
		<checklist condition="not ok and rate">
			<check id="ok" type="EQU" field="ok">true</check>
			<threshold id="rate" group_by="actor" range="60s" local_cache="true">1</threshold>
		</checklist>
	</rule></root>`)

	// The threshold fires on every second event, even though 'ok' is false.
	var hits []int
	for i := 0; i < 4; i++ {
		hits = append(hits, len(rs.EngineCheck(map[string]any{"actor": "x", "ok": "false"})))
	}
	if len(hits) != 4 || hits[0] != 0 || hits[1] != 1 || hits[2] != 0 || hits[3] != 1 {
		t.Fatalf("hits = %v, want [0 1 0 1]", hits)
	}
	// When 'ok' matches, the negated operand is false and the rule cannot fire.
	rs2 := buildThresholdRuleset(t, `<root type="DETECTION"><rule id="r">
		<checklist condition="not ok and rate">
			<check id="ok" type="EQU" field="ok">true</check>
			<threshold id="rate" group_by="actor" range="60s" local_cache="true">1</threshold>
		</checklist>
	</rule></root>`)
	for i := 0; i < 4; i++ {
		if got := len(rs2.EngineCheck(map[string]any{"actor": "y", "ok": "true"})); got != 0 {
			t.Fatalf("event %d: a true operand under 'not' must block the rule", i+1)
		}
	}
}

func boolText(v bool) string {
	if v {
		return "1"
	}
	return "0"
}
