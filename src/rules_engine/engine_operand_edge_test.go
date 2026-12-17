package rules_engine

// Edge cases around condition operands, hoisted writes and state isolation.

import (
	"strings"
	"testing"

	"AgentSmith-HUB/common"
)

// Repeating the same operand inside one condition must not add the operand
// twice: the checklist holds it once and the expression reads its result twice.
func TestRepeatedOperandInOneCondition(t *testing.T) {
	rs := buildThresholdRuleset(t, `<root type="DETECTION"><rule id="r">
		<threshold id="rate" group_by="actor" range="60s" local_cache="true">1</threshold>
		<checklist condition="rate or rate">
			<check id="ok" type="EQU" field="ok">true</check>
		</checklist>
	</rule></root>`)

	// One increment per event: it fires on the second event, not the first.
	var hits []int
	for i := 0; i < 4; i++ {
		hits = append(hits, len(rs.EngineCheck(map[string]any{"actor": "a", "ok": "true"})))
	}
	if len(hits) != 4 || hits[0] != 0 || hits[1] != 1 || hits[2] != 0 || hits[3] != 1 {
		t.Fatalf("hits = %v, want [0 1 0 1]", hits)
	}
	for _, cl := range rs.Rules[0].ChecklistMap {
		if len(cl.ThresholdNodes) != 1 {
			t.Fatalf("the shared operand must be attached once, got %d", len(cl.ThresholdNodes))
		}
	}
}

// Counters are scoped per rule: two rules using the same group_by never share
// a counter.
func TestThresholdCountersAreScopedPerRule(t *testing.T) {
	rs := buildThresholdRuleset(t, `<root type="DETECTION">
		<rule id="one">
			<checklist condition="rate"><check id="ok" type="EQU" field="ok">true</check></checklist>
			<threshold id="rate" group_by="actor" range="60s" local_cache="true">1</threshold>
		</rule>
		<rule id="two">
			<checklist condition="rate"><check id="ok" type="EQU" field="ok">true</check></checklist>
			<threshold id="rate" group_by="actor" range="60s" local_cache="true">1</threshold>
		</rule>
	</root>`)

	event := map[string]any{"actor": "a", "ok": "true"}
	// Each rule has its own counter, both seeded on the first event.
	if got := len(rs.EngineCheck(event)); got != 0 {
		t.Fatalf("first event: got %d", got)
	}
	// Both counters cross their threshold on the second event.
	if got := len(rs.EngineCheck(event)); got != 2 {
		t.Fatalf("both rules should fire, got %d", got)
	}
}

// A checklist inside a CEP event cannot name a rule-level element: the binding
// only applies to rule-level checklists. The reference is reported as unknown.
func TestSequenceEventChecklistCannotBindRuleLevelOperand(t *testing.T) {
	raw := `<root type="DETECTION"><rule id="r">
		<check id="shared" type="EQU" field="shared">true</check>
		<sequence within="60s" group_by="actor">
			<event id="e1">
				<checklist condition="shared"><check id="ok" type="EQU" field="ok">true</check></checklist>
			</event>
			<event id="e2"><check type="EQU" field="ok">true</check></event>
			<condition>e1 -&gt; e2</condition>
		</sequence>
	</rule></root>`
	err := Verify("", raw)
	if err == nil {
		t.Fatal("an event checklist must not resolve a rule-level element")
	}
	if !strings.Contains(err.Error(), "unknown checklist condition reference") {
		t.Fatalf("unexpected error: %v", err)
	}
}

// modify and del are rule-level operations and are rejected inside a checklist
// for the same reason append is: they would run before the condition.
func TestModifyAndDelInsideChecklistAreRejected(t *testing.T) {
	for _, elem := range []string{
		`<modify field="severity">high</modify>`,
		`<del>scratch</del>`,
	} {
		err := verifyRuleBody(t, `<checklist condition="ok">
			<check id="ok" type="EQU" field="ok">true</check>
			`+elem+`
		</checklist>`)
		if err == nil || !strings.Contains(err.Error(), "unsupported element") {
			t.Fatalf("%s inside a checklist must be rejected, got %v", elem, err)
		}
	}

	// At rule level they still run, in document order, after the checklist.
	rs := buildRulesetFromXML(t, `<root type="DETECTION"><rule id="r">
		<checklist condition="ok">
			<check id="ok" type="EQU" field="ok">true</check>
		</checklist>
		<modify field="severity">high</modify>
		<del>scratch</del>
	</rule></root>`)
	out := rs.EngineCheck(map[string]any{"ok": "true", "scratch": "x"})
	if len(out) != 1 {
		t.Fatalf("expected a hit, got %d", len(out))
	}
	if out[0]["severity"] != "high" {
		t.Errorf("modify did not run: %v", out[0]["severity"])
	}
	if _, exists := out[0]["scratch"]; exists {
		t.Error("del did not run")
	}
}

// A checklist whose sharedThresholds cache is nil must not panic when it holds
// a shared threshold. executeCheckList is called with nil from the iterator
// path, so this pins the guard.
func TestSharedThresholdWithNilCacheDoesNotPanic(t *testing.T) {
	rs := buildThresholdRuleset(t, `<root type="DETECTION"><rule id="r">
		<threshold id="rate" group_by="actor" range="60s" local_cache="true">1</threshold>
		<checklist condition="rate"><check id="ok" type="EQU" field="ok">true</check></checklist>
		<checklist condition="rate"><check id="ok" type="EQU" field="ok">true</check></checklist>
	</rule></root>`)

	rule := &rs.Rules[0]
	var op int
	for id, cl := range rule.ChecklistMap {
		for _, th := range cl.ThresholdNodes {
			if th.shared {
				op = id
				break
			}
		}
	}
	if op == 0 {
		t.Fatal("expected a shared threshold in some checklist")
	}
	// Must not panic: a nil cache is accepted and the threshold is evaluated
	// through the per-event check cache instead.
	cache := map[string]common.CheckCoreCache{}
	_ = rs.executeCheckList(rule, op, map[string]any{"actor": "a", "ok": "true"}, cache, nil)
}
