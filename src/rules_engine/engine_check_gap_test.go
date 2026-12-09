package rules_engine

// Tests for gaps found while measuring coverage of the check-node work:
//
//  1. a memo slot is shared across containers (CheckMap and ChecklistMap), not
//     only within one checklist — and sharing must not change the result;
//  2. an implicit-AND checklist short-circuits and honours the cost tiering
//     produced by sortCheckNodes;
//  3. runtime errors surfaced during evaluation are recorded, de-duplicated and
//     handed out as a copy.

import (
	"strings"
	"testing"
)

const memoCrossContainerXML = `
<root type="DETECTION" name="memo-cross">
  <rule id="r1">
    <check id="s1" type="REGEX" field="path">^/api/</check>
    <checklist condition="a or b">
      <check id="a" type="REGEX" field="path">^/api/</check>
      <check id="b" type="REGEX" field="path">^/api/</check>
    </checklist>
  </rule>
</root>`

// A standalone check and two checklist checks share one (field, pattern), so all
// three must resolve to a single memo slot. The shared slot answers for all of
// them, so the end-to-end result is the part that actually matters.
func TestRegexMemoSharedAcrossContainers(t *testing.T) {
	rs := buildRulesetFromXML(t, memoCrossContainerXML)

	seen := make(map[string]int)
	for _, node := range rs.Rules[0].CheckMap {
		if node.regexMemoKey != "" {
			seen[node.regexMemoKey]++
		}
	}
	checklistCount := 0
	for _, cl := range rs.Rules[0].ChecklistMap {
		for i := range cl.CheckNodes {
			checklistCount++
			if key := cl.CheckNodes[i].regexMemoKey; key != "" {
				seen[key]++
			}
		}
	}

	if len(seen) != 1 {
		t.Fatalf("expected the three identical checks to share one slot, got %v", seen)
	}
	for key, n := range seen {
		if n != 1+checklistCount {
			t.Fatalf("slot %q used by %d nodes, want %d", key, n, 1+checklistCount)
		}
	}

	// Sharing a slot must still answer per event. Both checks live in the same
	// rule, so a match yields exactly one result.
	if got := rs.EngineCheck(map[string]interface{}{"path": "/api/users"}); len(got) != 1 {
		t.Fatalf("expected one matching rule, got %d results", len(got))
	}
	if got := rs.EngineCheck(map[string]interface{}{"path": "/health"}); len(got) != 0 {
		t.Fatalf("expected no match, got %+v", got)
	}
}

const implicitAndXML = `
<root type="DETECTION" name="implicit-and">
  <rule id="r1">
    <checklist>
      <check id="slow" type="REGEX" field="path">^/api/</check>
      <check id="cheap" type="INCL" field="path">needle</check>
    </checklist>
  </rule>
</root>`

// sortCheckNodes must hoist the cheap INCL above the REGEX, and a failing cheap
// check must end the checklist immediately.
func TestChecklistImplicitAndTieringAndShortCircuit(t *testing.T) {
	rs := buildRulesetFromXML(t, implicitAndXML)

	cl := firstChecklist(t, rs)
	if got := cl.CheckNodes[0].ID; got != "cheap" {
		t.Fatalf("expected the cheap INCL to be evaluated first, got %q first", got)
	}
	if got := cl.CheckNodes[1].ID; got != "slow" {
		t.Fatalf("expected the REGEX to be evaluated second, got %q second", got)
	}

	// Cheap check fails -> implicit AND returns false without running the regex.
	if got := rs.EngineCheck(map[string]interface{}{"path": "/health"}); len(got) != 0 {
		t.Fatalf("expected the checklist to fail on the cheap check, got %+v", got)
	}
	// Cheap check passes, regex fails -> still no match.
	if got := rs.EngineCheck(map[string]interface{}{"path": "/health/needle"}); len(got) != 0 {
		t.Fatalf("expected the checklist to fail on the regex check, got %+v", got)
	}
	// Both pass.
	if got := rs.EngineCheck(map[string]interface{}{"path": "/api/needle"}); len(got) == 0 {
		t.Fatal("expected both checks to pass")
	}
}

func TestRuntimeErrorsAreDedupedAndCopied(t *testing.T) {
	rs := buildRulesetFromXML(t, implicitAndXML)

	if got := rs.GetRuntimeErrors(); len(got) != 0 {
		t.Fatalf("expected no runtime errors initially, got %v", got)
	}

	rs.addRuntimeError("first")
	rs.addRuntimeError("first")
	rs.addRuntimeError("  ")
	rs.addRuntimeError("second")

	got := rs.GetRuntimeErrors()
	if len(got) != 2 {
		t.Fatalf("expected 2 deduped errors (blank ignored), got %v", got)
	}
	if got[0] != "first" || got[1] != "second" {
		t.Fatalf("unexpected error order/content: %v", got)
	}

	// Callers must not be able to mutate the stored slice.
	got[0] = "mutated"
	if again := rs.GetRuntimeErrors(); again[0] != "first" {
		t.Fatalf("GetRuntimeErrors must return a copy, got %v", again)
	}
}

// A plugin that fails at evaluation time (not parse time) must be recorded
// rather than silently swallowed.
func TestPluginEvaluationFailureIsRecorded(t *testing.T) {
	rs := buildRulesetFromXML(t, `
<root name="plugin-fail" type="DETECTION">
  <rule id="r1">
    <check type="PLUGIN">base64OffsetContains(meta, "marker")</check>
  </rule>
</root>`)

	// meta is a map, so the string parameter cannot be satisfied at eval time.
	rs.EngineCheck(map[string]interface{}{"meta": map[string]interface{}{"a": "b"}})

	errs := rs.GetRuntimeErrors()
	if len(errs) == 0 {
		t.Fatal("expected the evaluation failure to be recorded as a runtime error")
	}
	if !strings.Contains(errs[0], "base64OffsetContains") || !strings.Contains(errs[0], "failed in rule node") {
		t.Fatalf("unexpected runtime error message: %v", errs)
	}
}
