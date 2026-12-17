package rules_engine

// Syntax features combined across containers.
//
// A few elements are only meaningful at rule level, but the parser recognises
// them by tag name in any position. The cases below pin what happens when they
// appear inside a checklist or an iterator, together with the dynamic "_$field"
// reference inside a condition operand.

import (
	"strings"
	"testing"
)

// A "$_" reference resolves against the event, and it keeps working when its
// host check is an operand of a condition.
func TestDynamicReferenceInsideChecklist(t *testing.T) {
	rs := buildRulesetFromXML(t, `<root type="DETECTION"><rule id="r">
		<checklist condition="same">
			<check id="same" type="EQU" field="left" logic="OR" delimiter="|">_$right|other</check>
		</checklist>
	</rule></root>`)

	if got := len(rs.EngineCheck(map[string]any{"left": "v", "right": "v"})); got != 1 {
		t.Errorf("the dynamic candidate should match, got %d", got)
	}
	if got := len(rs.EngineCheck(map[string]any{"left": "other", "right": "w"})); got != 1 {
		t.Errorf("the literal candidate should still match, got %d", got)
	}
	if got := len(rs.EngineCheck(map[string]any{"left": "v", "right": "w"})); got != 0 {
		t.Errorf("neither candidate matches, got %d", got)
	}
}

// The same check declared at rule level and named by the condition.
func TestDynamicReferenceOnBoundCheck(t *testing.T) {
	rs := buildRulesetFromXML(t, `<root type="DETECTION"><rule id="r">
		<check id="same" type="EQU" field="left" logic="OR" delimiter="|">_$right|other</check>
		<checklist condition="same">
			<check id="ok" type="EQU" field="ok">true</check>
		</checklist>
	</rule></root>`)

	if got := len(rs.EngineCheck(map[string]any{"left": "v", "right": "v", "ok": "true"})); got != 1 {
		t.Errorf("bound check with a dynamic candidate should match, got %d", got)
	}
	if got := len(rs.EngineCheck(map[string]any{"left": "v", "right": "w", "ok": "true"})); got != 0 {
		t.Errorf("bound check must still see the event field, got %d", got)
	}
}

// append, modify and del are rule-level operations. Written inside a checklist
// they would otherwise be hoisted in document order and run before the
// checklist is evaluated, so they are rejected instead.
func TestRuleLevelWritesInsideChecklistAreRejected(t *testing.T) {
	for _, elem := range []string{
		`<append field="wrote">yes</append>`,
		`<modify field="severity">high</modify>`,
		`<del>scratch</del>`,
		`<plugin>noop()</plugin>`,
	} {
		err := verifyRuleBody(t, `<checklist condition="ok">
			<check id="ok" type="EQU" field="ok">true</check>
			`+elem+`
		</checklist>`)
		if err == nil || !strings.Contains(err.Error(), "unsupported element") {
			t.Fatalf("%s inside a checklist must be rejected, got %v", elem, err)
		}
	}

	// The same elements at rule level keep working.
	rs := buildRulesetFromXML(t, `<root type="EXCLUDE"><rule id="r">
		<checklist condition="ok"><check id="ok" type="EQU" field="ok">true</check></checklist>
		<append field="wrote">yes</append>
	</rule></root>`)
	// The rule matches, so the event is dropped; and the append is a rule-level
	// step that runs after the checklist.
	if out := rs.EngineCheck(map[string]any{"ok": "true"}); len(out) != 0 {
		t.Fatalf("the rule should exclude the event, got %d results", len(out))
	}
	if out := rs.EngineCheck(map[string]any{"ok": "false"}); len(out) != 1 || out[0]["wrote"] != "yes" {
		t.Fatalf("a rule-level append still runs before the rule result: %+v", out)
	}
}

// <mask> is rejected anywhere but directly under <rule>.
func TestMaskPlacementIsEnforced(t *testing.T) {
	for _, body := range []string{
		`<checklist condition="a"><check id="a" type="EQU" field="k">1</check><mask field="m"/></checklist>`,
		`<iterator type="ANY" field="items" variable="it"><check type="EQU" field="it">ok</check><mask field="m"/></iterator>`,
	} {
		err := verifyRuleBody(t, body)
		if err == nil || !strings.Contains(err.Error(), "<mask> must be a direct child of <rule>") {
			t.Fatalf("mask placement in %s: got %v", body, err)
		}
	}
}

// An unrecognised tag is rejected inside both containers.
func TestUnknownTagIsRejectedInBothContainers(t *testing.T) {
	inChecklist := verifyRuleBody(t,
		`<checklist condition="a"><check id="a" type="EQU" field="k">1</check><mystery/></checklist>`)
	if inChecklist == nil || !strings.Contains(inChecklist.Error(), "unsupported element") {
		t.Fatalf("an unknown tag in a checklist must be rejected, got %v", inChecklist)
	}

	inIterator := verifyRuleBody(t,
		`<iterator type="ANY" field="items" variable="it"><check type="EQU" field="it">ok</check><mystery/></iterator>`)
	if inIterator == nil || !strings.Contains(inIterator.Error(), "unsupported element") {
		t.Fatalf("an unknown tag in an iterator must be rejected, got %v", inIterator)
	}

	// A rule-level write inside an iterator is rejected for the same reason:
	// it would run against the event instead of the item.
	inIteratorWrite := verifyRuleBody(t,
		`<iterator type="ANY" field="items" variable="it"><check type="EQU" field="it">ok</check><append field="x">1</append></iterator>`)
	if inIteratorWrite == nil || !strings.Contains(inIteratorWrite.Error(), "unsupported element") {
		t.Fatalf("a write inside an iterator must be rejected, got %v", inIteratorWrite)
	}
}

// A bound operand and an EXCLUDE root stack the same way as under DETECTION.
func TestBoundOperandUnderExclude(t *testing.T) {
	rs := buildRulesetFromXML(t, `<root type="EXCLUDE"><rule id="r">
		<check id="secretive" type="EQU" field="flag">yes</check>
		<checklist condition="secretive and ok">
			<check id="ok" type="EQU" field="ok">true</check>
		</checklist>
	</rule></root>`)

	// Both the bound check and the local check must hold.
	if out := rs.EngineCheck(map[string]any{"flag": "yes", "ok": "true"}); len(out) != 0 {
		t.Fatalf("the matching event should be excluded, got %d results", len(out))
	}
	if out := rs.EngineCheck(map[string]any{"flag": "no", "ok": "true"}); len(out) != 1 {
		t.Fatalf("a non-matching event must pass through, got %d results", len(out))
	}
	if out := rs.EngineCheck(map[string]any{"flag": "yes", "ok": "false"}); len(out) != 1 {
		t.Fatalf("the local check must still gate the exclusion, got %d results", len(out))
	}
}
