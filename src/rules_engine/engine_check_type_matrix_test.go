package rules_engine

// Check types as condition operands, and wider conditions.
//
// A checklist operand is an ordinary check, so every comparison type must work
// the same inside a condition as it does at rule level. The matrix below drives
// one check per type through the condition path.

import (
	"fmt"
	"strings"
	"testing"
)

func TestCheckTypesInsideCondition(t *testing.T) {
	type tc struct {
		name  string
		attrs string // attributes after id="hit"
		value string
		data  map[string]any
		want  bool
	}
	cases := []tc{
		{"EQU match", `type="EQU" field="k"`, "abc", map[string]any{"k": "abc"}, true},
		{"EQU mismatch", `type="EQU" field="k"`, "abc", map[string]any{"k": "abcd"}, false},
		{"NEQ match", `type="NEQ" field="k"`, "abc", map[string]any{"k": "xyz"}, true},
		{"INCL match", `type="INCL" field="k"`, "b", map[string]any{"k": "abc"}, true},
		{"INCL mismatch", `type="INCL" field="k"`, "z", map[string]any{"k": "abc"}, false},
		{"NI match", `type="NI" field="k"`, "z", map[string]any{"k": "abc"}, true},
		{"START match", `type="START" field="k"`, "ab", map[string]any{"k": "abc"}, true},
		{"END match", `type="END" field="k"`, "bc", map[string]any{"k": "abc"}, true},
		{"MT match", `type="MT" field="k"`, "10", map[string]any{"k": "11"}, true},
		{"MT mismatch", `type="MT" field="k"`, "10", map[string]any{"k": "9"}, false},
		{"LT match", `type="LT" field="k"`, "10", map[string]any{"k": "9"}, true},
		{"ISNULL empty", `type="ISNULL" field="k"`, "", map[string]any{"k": ""}, true},
		{"NOTNULL", `type="NOTNULL" field="k"`, "", map[string]any{"k": "x"}, true},
		{"REGEX match", `type="REGEX" field="k"`, "^a.c$", map[string]any{"k": "abc"}, true},
		{"REGEX mismatch", `type="REGEX" field="k"`, "^a.c$", map[string]any{"k": "ab"}, false},
		{"logic OR hits", `type="EQU" field="k" logic="OR" delimiter="|"`, "a|b", map[string]any{"k": "b"}, true},
		{"logic AND needs both", `type="INCL" field="k" logic="AND" delimiter="|"`, "a|b", map[string]any{"k": "a"}, false},
		{"logic AND both present", `type="INCL" field="k" logic="AND" delimiter="|"`, "a|b", map[string]any{"k": "ab"}, true},
		{"missing field never matches", `type="EQU" field="absent"`, "x", map[string]any{"k": "x"}, false},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			raw := `<root type="DETECTION"><rule id="r">` +
				`<checklist condition="hit"><check id="hit" ` + c.attrs + `>` + c.value + `</check></checklist>` +
				`</rule></root>`
			rs := buildRulesetFromXML(t, raw)
			if got := len(rs.EngineCheck(c.data)) > 0; got != c.want {
				t.Fatalf("hit = %t, want %t", got, c.want)
			}
		})
	}
}

// A condition with more operands than the small tables above still resolves
// every operand to its own slot.
func TestWideConditionResolvesEveryOperand(t *testing.T) {
	const count = 12
	var checks, names strings.Builder
	names.WriteString("o0")
	for i := 0; i < count; i++ {
		if i > 0 {
			names.WriteString(" or ")
		}
		fmt.Fprintf(&checks, `<check id="o%d" type="EQU" field="f%d">1</check>`, i, i)
		if i > 0 {
			names.WriteString(fmt.Sprintf("o%d", i))
		}
	}
	raw := `<root type="DETECTION"><rule id="r"><checklist condition="` + names.String() + `">` +
		checks.String() + `</checklist></rule></root>`
	rs := buildRulesetFromXML(t, raw)

	for i := 0; i < count; i++ {
		data := map[string]any{}
		for k := 0; k < count; k++ {
			data[fmt.Sprintf("f%d", k)] = "0"
		}
		data[fmt.Sprintf("f%d", i)] = "1"
		if got := len(rs.EngineCheck(data)); got != 1 {
			t.Fatalf("operand o%d alone should satisfy the condition, got %d", i, got)
		}
	}
	none := map[string]any{}
	for k := 0; k < count; k++ {
		none[fmt.Sprintf("f%d", k)] = "0"
	}
	if got := len(rs.EngineCheck(none)); got != 0 {
		t.Fatalf("no operand matches, got %d", got)
	}
}

// IDs are scoped to their rule: two rules may reuse the same check id in their
// own checklists without interfering.
func TestConditionOperandIDsAreScopedPerRule(t *testing.T) {
	rs := buildRulesetFromXML(t, `<root type="DETECTION">
		<rule id="first">
			<checklist condition="hit"><check id="hit" type="EQU" field="a">1</check></checklist>
		</rule>
		<rule id="second">
			<checklist condition="hit"><check id="hit" type="EQU" field="b">1</check></checklist>
		</rule>
	</root>`)

	if got := len(rs.EngineCheck(map[string]any{"a": "1", "b": "0"})); got != 1 {
		t.Fatalf("only the first rule should match, got %d", got)
	}
	if got := len(rs.EngineCheck(map[string]any{"a": "1", "b": "1"})); got != 2 {
		t.Fatalf("both rules should match, got %d", got)
	}
	out := rs.EngineCheck(map[string]any{"a": "0", "b": "1"})
	if len(out) != 1 || out[0][HitRuleIdFieldName] != "TEST.RS.second" {
		t.Fatalf("expected only the second rule, got %v", out)
	}
}

// A rule-level operand binds only inside its own rule; a second rule with the
// same name is unaffected.
func TestRuleLevelOperandBindingIsScopedPerRule(t *testing.T) {
	rs := buildRulesetFromXML(t, `<root type="DETECTION">
		<rule id="bound">
			<check id="shared" type="EQU" field="g">true</check>
			<checklist condition="shared"><check id="ok" type="EQU" field="ok">true</check></checklist>
		</rule>
		<rule id="plain">
			<checklist condition="shared"><check id="shared" type="EQU" field="g">true</check></checklist>
		</rule>
	</root>`)

	if got := queueSummary(&rs.Rules[0]); len(got) != 1 || got[0] != "checklist" {
		t.Fatalf("first rule queue = %v", got)
	}
	if got := queueSummary(&rs.Rules[1]); len(got) != 1 || got[0] != "checklist" {
		t.Fatalf("second rule queue = %v", got)
	}
	// Both rules resolve 'shared' and match together.
	if got := len(rs.EngineCheck(map[string]any{"g": "true", "ok": "true"})); got != 2 {
		t.Fatalf("expected both rules to match, got %d", got)
	}
	if got := len(rs.EngineCheck(map[string]any{"g": "false", "ok": "true"})); got != 0 {
		t.Fatalf("neither rule should match, got %d", got)
	}
}
