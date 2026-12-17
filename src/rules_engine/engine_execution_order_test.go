package rules_engine

// Where an operation runs, not just whether it runs.
//
// A rule's operations are a document-ordered list, and a condition operand that
// is declared elsewhere in the rule is evaluated at the checklist that names it.
// These tests use visible side effects (writes that happen between the two
// positions) to prove the evaluation point, which a pure hit/no-hit assertion
// cannot distinguish.

import (
	"testing"
)

// A bound check is evaluated where its checklist sits, so a write that happens
// in between changes what it reads.
func TestBoundCheckEvaluatesAtChecklistPosition(t *testing.T) {
	rs := buildRulesetFromXML(t, `<root type="DETECTION"><rule id="r">
		<check id="tag_is_original" type="EQU" field="tag">original</check>
		<modify field="tag">changed</modify>
		<checklist condition="tag_is_original">
			<check id="ok" type="EQU" field="ok">true</check>
		</checklist>
	</rule></root>`)

	// The check is declared before the modify. If it ran there it would read
	// "original" and pass; because it is bound into the later checklist it reads
	// the modified value and fails.
	if got := len(rs.EngineCheck(map[string]any{"tag": "original", "ok": "true"})); got != 0 {
		t.Fatalf("a bound check must evaluate after the modify, got %d hits", got)
	}
	// Same rule, the value the checklist actually sees.
	rs2 := buildRulesetFromXML(t, `<root type="DETECTION"><rule id="r">
		<check id="tag_is_changed" type="EQU" field="tag">changed</check>
		<modify field="tag">changed</modify>
		<checklist condition="tag_is_changed">
			<check id="ok" type="EQU" field="ok">true</check>
		</checklist>
	</rule></root>`)
	if got := len(rs2.EngineCheck(map[string]any{"tag": "original", "ok": "true"})); got != 1 {
		t.Fatalf("the bound check should see the modified value, got %d hits", got)
	}
}

// A bound threshold counts at the checklist, so a group_by field written just
// above the checklist is visible to it.
func TestBoundThresholdCountsAtChecklistPosition(t *testing.T) {
	build := func() *Ruleset {
		return buildThresholdRuleset(t, `<root type="DETECTION"><rule id="r">
			<threshold id="rate" group_by="stage" range="60s" local_cache="true">1</threshold>
			<append field="stage">2</append>
			<checklist condition="rate"><check id="ok" type="EQU" field="ok">true</check></checklist>
		</rule></root>`)
	}
	rs := build()
	// If the threshold ran where it is declared, 'stage' would be absent and it
	// could never count. It runs at the checklist, after the append.
	if got := thresholdHits(rs, 2, map[string]any{"ok": "true"}); got[0] != 0 || got[1] != 1 {
		t.Fatalf("bound threshold hits = %v, want [0 1]: the group field is written before the checklist", got)
	}
}

// Writes and conditions interleave in document order.
func TestWritesInterleavedWithConditions(t *testing.T) {
	rs := buildRulesetFromXML(t, `<root type="DETECTION"><rule id="r">
		<append field="mark">1</append>
		<checklist condition="mark_is_one"><check id="mark_is_one" type="EQU" field="mark">1</check></checklist>
		<append field="second">2</append>
		<modify field="mark">9</modify>
		<mask field="secret"/>
		<del>scratch</del>
	</rule></root>`)

	out := rs.EngineCheck(map[string]any{"secret": "s", "scratch": "s"})
	if len(out) != 1 {
		t.Fatalf("the rule should match: %d results", len(out))
	}
	if got := out[0]["mark"]; got != "9" {
		t.Errorf("mark = %v, want the later modify to win", got)
	}
	if got := out[0]["second"]; got != "2" {
		t.Errorf("second = %v", got)
	}
	if got := out[0]["secret"]; got != defaultMaskReplacement {
		t.Errorf("secret = %v", got)
	}
	if _, exists := out[0]["scratch"]; exists {
		t.Error("scratch should be deleted")
	}
}

// Deleting a field before a check that reads it makes the check fail; the other
// order matches.
func TestDeleteBeforeCheckBlocksIt(t *testing.T) {
	deleted := buildRulesetFromXML(t, `<root type="DETECTION"><rule id="r">
		<del>field</del>
		<check type="EQU" field="field">value</check>
	</rule></root>`)
	if got := len(deleted.EngineCheck(map[string]any{"field": "value"})); got != 0 {
		t.Fatalf("a deleted field must not satisfy a later check, got %d", got)
	}

	before := buildRulesetFromXML(t, `<root type="DETECTION"><rule id="r">
		<check type="EQU" field="field">value</check>
		<del>field</del>
	</rule></root>`)
	out := before.EngineCheck(map[string]any{"field": "value"})
	if len(out) != 1 {
		t.Fatalf("the check runs before the delete, got %d", len(out))
	}
	if _, exists := out[0]["field"]; exists {
		t.Error("the field should be gone from the output")
	}
}

// A mask is visible to a later check, so masking before a check changes the
// outcome while masking after it does not.
func TestMaskBeforeCheckChangesOutcome(t *testing.T) {
	before := buildRulesetFromXML(t, `<root type="DETECTION"><rule id="r">
		<mask field="v">[M]</mask>
		<check type="EQU" field="v">[M]</check>
	</rule></root>`)
	if got := len(before.EngineCheck(map[string]any{"v": "secret"})); got != 1 {
		t.Fatalf("the check should see the masked value, got %d", got)
	}

	after := buildRulesetFromXML(t, `<root type="DETECTION"><rule id="r">
		<check type="EQU" field="v">secret</check>
		<mask field="v">[M]</mask>
	</rule></root>`)
	out := after.EngineCheck(map[string]any{"v": "secret"})
	if len(out) != 1 {
		t.Fatalf("the check should see the original value, got %d", len(out))
	}
	if got := out[0]["v"]; got != "[M]" {
		t.Fatalf("the value should be masked in the output, got %v", got)
	}
}

// Two mandatory steps keep their own document position, so an append between
// them is visible to the later one only.
func TestAppendBetweenMandatorySteps(t *testing.T) {
	after := buildRulesetFromXML(t, `<root type="DETECTION"><rule id="r">
		<append field="late">filled</append>
		<checklist condition="sees_late"><check id="sees_late" type="EQU" field="late">filled</check></checklist>
	</rule></root>`)
	if got := len(after.EngineCheck(map[string]any{})); got != 1 {
		t.Fatalf("the checklist runs after the append, got %d", got)
	}

	before := buildRulesetFromXML(t, `<root type="DETECTION"><rule id="r">
		<checklist condition="sees_late"><check id="sees_late" type="EQU" field="late">filled</check></checklist>
		<append field="late">filled</append>
	</rule></root>`)
	if got := len(before.EngineCheck(map[string]any{})); got != 0 {
		t.Fatalf("the checklist runs before the append, got %d", got)
	}
}

// The iteration context contains only the loop variable. A check inside an
// iterator cannot read an event field, even one that is present, so a mixed
// condition silently never matches. This is documented behaviour, pinned here so
// the trap is visible in the suite.
func TestIteratorContextHidesOuterFields(t *testing.T) {
	onlyItem := buildRulesetFromXML(t, `<root type="DETECTION"><rule id="r">
		<iterator type="ANY" field="items" variable="it"><check type="EQU" field="it">ok</check></iterator>
	</rule></root>`)
	if got := len(onlyItem.EngineCheck(map[string]any{"items": []any{"ok"}, "outer": "x"})); got != 1 {
		t.Fatalf("the variable check should match, got %d", got)
	}

	mixed := buildRulesetFromXML(t, `<root type="DETECTION"><rule id="r">
		<iterator type="ANY" field="items" variable="it">
			<check type="EQU" field="it">ok</check>
			<check type="EQU" field="outer">x</check>
		</iterator>
	</rule></root>`)
	if got := len(mixed.EngineCheck(map[string]any{"items": []any{"ok"}, "outer": "x"})); got != 0 {
		t.Fatalf("an outer field is invisible inside the iterator, got %d", got)
	}

	// The same two tests pass when the outer check moves outside the iterator,
	// which is how a mixed condition has to be written.
	outside := buildRulesetFromXML(t, `<root type="DETECTION"><rule id="r">
		<check type="EQU" field="outer">x</check>
		<iterator type="ANY" field="items" variable="it"><check type="EQU" field="it">ok</check></iterator>
	</rule></root>`)
	if got := len(outside.EngineCheck(map[string]any{"items": []any{"ok"}, "outer": "x"})); got != 1 {
		t.Fatalf("the outer check belongs beside the iterator, got %d", got)
	}
}
