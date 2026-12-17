package rules_engine

// A condition can name several rule-level operands at once, and the same
// operand can serve more than one condition. These cases stack a guard, a
// bound check, a bound iterator, a local check and a threshold in one rule.

import (
	"strings"
	"testing"
)

// A guard, a bound check, a bound iterator, a shared threshold and a local
// check all feed one condition.
func TestConditionMixesEveryOperandKind(t *testing.T) {
	rs := buildThresholdRuleset(t, `<root type="DETECTION"><rule id="r">
		<check id="g" type="EQU" field="g">true</check>
		<iterator type="ANY" field="items" variable="it">
			<check id="item" type="EQU" field="it">ok</check>
		</iterator>
		<threshold id="rate" group_by="actor" range="60s" local_cache="true">1</threshold>
		<checklist condition="(g or item) and (rate or local)">
			<check id="local" type="EQU" field="local">true</check>
		</checklist>
	</rule></root>`)

	event := func(actor, local string) map[string]any {
		return map[string]any{"g": "true", "items": []any{"x"}, "actor": actor, "local": local}
	}
	// rate is false on the first event and true on the second.
	if got := len(rs.EngineCheck(event("a", "false"))); got != 0 {
		t.Fatalf("event 1: (g or item)=true, (rate or local)=false, got %d", got)
	}
	if got := len(rs.EngineCheck(event("a", "false"))); got != 1 {
		t.Fatalf("event 2: rate is now true, got %d", got)
	}
	if got := len(rs.EngineCheck(event("a", "false"))); got != 0 {
		t.Fatalf("event 3: the counter reset, got %d", got)
	}
	// A fresh actor whose counter has not fired yet: the local operand alone
	// satisfies the right-hand side, so the rule matches on the first event.
	if got := len(rs.EngineCheck(event("b", "true"))); got != 1 {
		t.Fatalf("a local operand alone must satisfy the condition, got %d", got)
	}
	// Hit fields include every field read anywhere in the rule.
	for _, field := range []string{"g", "items", "actor", "local", "it"} {
		found := false
		for _, f := range rs.Rules[0].HitFields {
			if f == field {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("hit fields %v missing %q", rs.Rules[0].HitFields, field)
		}
	}
}

// One rule-level check named by two checklists is an operand of both, so each
// condition independently includes its value.
func TestOneBoundCheckFeedsTwoConditions(t *testing.T) {
	rs := buildRulesetFromXML(t, `<root type="DETECTION"><rule id="r">
		<check id="guard" type="EQU" field="g">true</check>
		<checklist condition="guard and a">
			<check id="a" type="EQU" field="a">true</check>
		</checklist>
		<checklist condition="guard and b">
			<check id="b" type="EQU" field="b">true</check>
		</checklist>
	</rule></root>`)

	// The rule is a conjunction of both checklists, so all three must hold.
	all := map[string]any{"g": "true", "a": "true", "b": "true"}
	if got := len(rs.EngineCheck(all)); got != 1 {
		t.Fatalf("all three hold: got %d", got)
	}
	noGuard := map[string]any{"g": "false", "a": "true", "b": "true"}
	if got := len(rs.EngineCheck(noGuard)); got != 0 {
		t.Fatalf("the guard fails both conditions: got %d", got)
	}
	noB := map[string]any{"g": "true", "a": "true", "b": "false"}
	if got := len(rs.EngineCheck(noB)); got != 0 {
		t.Fatalf("the second checklist must still gate the rule: got %d", got)
	}
	if got := queueSummary(&rs.Rules[0]); len(got) != 2 || got[0] != "checklist" || got[1] != "checklist" {
		t.Fatalf("a bound check must not remain in the queue: %v", got)
	}
}

// Condition IDs are case-sensitive.
func TestConditionIDsAreCaseSensitive(t *testing.T) {
	err := verifyRuleBody(t, `<checklist condition="A"><check id="a" type="EQU" field="k">1</check></checklist>`)
	if err == nil {
		t.Fatal("an upper-case reference must not resolve")
	}
	if !strings.Contains(err.Error(), "unknown checklist condition reference") {
		t.Fatalf("unexpected error: %v", err)
	}
}

// A checklist with no condition and no check or threshold of its own is still
// rejected: an iterator alone cannot satisfy it.
func TestPlainChecklistNeedsNodes(t *testing.T) {
	err := verifyRuleBody(t, `<checklist>
		<iterator type="ANY" field="items" variable="it"><check type="EQU" field="it">ok</check></iterator>
	</checklist>`)
	if err == nil || !strings.Contains(err.Error(), "at least one check node or threshold node") {
		t.Fatalf("a condition-less checklist with only an iterator must be rejected, got %v", err)
	}
}

// Deep parentheses and reassociation evaluate the same boolean function as the
// flat expression.
func TestDeeplyParenthesisedCondition(t *testing.T) {
	rs := buildRulesetFromXML(t, `<root type="DETECTION"><rule id="r">
		<checklist condition="((a or b) and (not c or a)) and (b or not (a and c))">
			<check id="a" type="EQU" field="a">1</check>
			<check id="b" type="EQU" field="b">1</check>
			<check id="c" type="EQU" field="c">1</check>
		</checklist>
	</rule></root>`)
	for i := 0; i < 8; i++ {
		a, b, c := i&1 != 0, i&2 != 0, i&4 != 0
		want := ((a || b) && (!c || a)) && (b || !(a && c))
		data := map[string]any{"a": boolText(a), "b": boolText(b), "c": boolText(c)}
		got := len(rs.EngineCheck(data)) > 0
		if got != want {
			t.Fatalf("a=%t b=%t c=%t: got %t, want %t", a, b, c, got, want)
		}
	}
}
