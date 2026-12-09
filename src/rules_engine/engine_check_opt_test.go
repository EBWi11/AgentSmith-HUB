package rules_engine

// Tests for the conservative check-node execution optimizations:
//
//  1. checklists iterate their node slice by index instead of copying each
//     CheckNodes value per evaluation;
//  2. the static-regex memo uses a compact slot key that stays in its own
//     namespace inside the shared per-event rule cache;
//  3. standalone checks (rule.CheckMap) take part in the same memo grouping.
//
// None of these are allowed to change rule semantics, so the tests below pin
// the observable behaviour as well as the internal invariants.

import (
	"fmt"
	"strings"
	"testing"
)

// Same field + same pattern twice, plus two near-misses that must not group.
const memoGroupingXML = `
<root type="DETECTION" name="memo-grouping">
  <rule id="r1">
    <checklist condition="a or b or c or d">
      <check id="a" type="REGEX" field="path">^/api/</check>
      <check id="b" type="REGEX" field="path">^/api/</check>
      <check id="c" type="REGEX" field="url">^/api/</check>
      <check id="d" type="REGEX" field="path">^/admin/</check>
    </checklist>
  </rule>
</root>`

// firstChecklist returns the single checklist of the single rule in xml.
func firstChecklist(tb testing.TB, rs *Ruleset) Checklist {
	tb.Helper()
	for _, checklist := range rs.Rules[0].ChecklistMap {
		return checklist
	}
	tb.Fatal("expected a checklist")
	return Checklist{}
}

func TestRegexMemoKeyGrouping(t *testing.T) {
	rs := buildRulesetFromXML(t, memoGroupingXML)
	cl := firstChecklist(t, rs)

	a, b, otherField, otherPattern := &cl.CheckNodes[0], &cl.CheckNodes[1], &cl.CheckNodes[2], &cl.CheckNodes[3]

	if a.regexMemoKey == "" || b.regexMemoKey == "" {
		t.Fatalf("identical static checks must be marked, got %q and %q", a.regexMemoKey, b.regexMemoKey)
	}
	if a.regexMemoKey != b.regexMemoKey {
		t.Fatalf("identical checks must share a memo key: %q != %q", a.regexMemoKey, b.regexMemoKey)
	}
	if otherField.regexMemoKey != "" {
		t.Fatalf("the same pattern on a different field must not be marked, got %q", otherField.regexMemoKey)
	}
	if otherPattern.regexMemoKey != "" {
		t.Fatalf("a different pattern on the same field must not be marked, got %q", otherPattern.regexMemoKey)
	}
}

func TestRegexMemoKeyIsCompactAndNamespaced(t *testing.T) {
	rs := buildRulesetFromXML(t, memoGroupingXML)
	cl := firstChecklist(t, rs)
	key := cl.CheckNodes[0].regexMemoKey

	if key == "" {
		t.Fatal("expected a memo key")
	}
	// The key shares a map with "_$" value entries; the NUL prefix is what keeps
	// a field path from ever colliding with it.
	if !strings.HasPrefix(key, "\x00regex\x00") {
		t.Fatalf("memo key must stay in its own namespace, got %q", key)
	}
	// The whole point of the slot indirection: the key must not carry the field
	// path or the pattern, otherwise every lookup hashes the pattern again.
	if strings.Contains(key, "path") || strings.Contains(key, "^/api/") {
		t.Fatalf("memo key must not embed the field or pattern, got %q", key)
	}
	if len(key) > 24 {
		t.Fatalf("memo key should be compact, got %d bytes: %q", len(key), key)
	}
}

func TestRegexMemoKeyIsIdempotent(t *testing.T) {
	rs := buildRulesetFromXML(t, memoGroupingXML)
	cl := firstChecklist(t, rs)

	before := make(map[string]string, len(cl.CheckNodes))
	for i := range cl.CheckNodes {
		before[cl.CheckNodes[i].ID] = cl.CheckNodes[i].regexMemoKey
	}

	// RulesetBuild already ran the marker once; a rebuild must not renumber or
	// accumulate state on already-marked nodes.
	markRepeatedChecklistRegexes(rs.Rules)

	for i := range cl.CheckNodes {
		if got, want := cl.CheckNodes[i].regexMemoKey, before[cl.CheckNodes[i].ID]; got != want {
			t.Fatalf("node %s: memo key changed on rebuild: %q -> %q", cl.CheckNodes[i].ID, want, got)
		}
	}
}

func TestRegexMemoKeyCoversStandaloneChecks(t *testing.T) {
	rs := buildRulesetFromXML(t, `
<root type="DETECTION" name="memo-standalone">
  <rule id="r1">
    <check id="s1" type="REGEX" field="path">^/api/</check>
    <check id="s2" type="REGEX" field="path">^/api/</check>
  </rule>
</root>`)

	if len(rs.Rules[0].CheckMap) != 2 {
		t.Fatalf("expected 2 standalone checks, got %d", len(rs.Rules[0].CheckMap))
	}

	keys := make(map[string]struct{}, 2)
	for _, node := range rs.Rules[0].CheckMap {
		keys[node.regexMemoKey] = struct{}{}
	}
	if _, unmarked := keys[""]; unmarked {
		t.Fatalf("standalone checks must take part in the memo, got keys %v", keys)
	}
	if len(keys) != 1 {
		t.Fatalf("identical standalone checks should share one memo key, got %v", keys)
	}
}

// The checklist loop now passes a pointer into the live node slice instead of a
// copy, so a mutation inside the executor would persist across events. Pin that
// the executor leaves every node untouched.
func TestChecklistExecutionDoesNotMutateNodes(t *testing.T) {
	type snapshot struct {
		ID, Type, Field, Value, Logic, Delimiter, Memo string
		Fields, Candidates                             int
	}
	take := func(cl Checklist) map[string]snapshot {
		out := make(map[string]snapshot, len(cl.CheckNodes))
		for i := range cl.CheckNodes {
			n := &cl.CheckNodes[i]
			out[n.ID] = snapshot{
				ID: n.ID, Type: n.Type, Field: n.Field, Value: n.Value,
				Logic: n.Logic, Delimiter: n.Delimiter, Memo: n.regexMemoKey,
				Fields: len(n.FieldList), Candidates: len(n.DelimiterFieldList),
			}
		}
		return out
	}

	rs := buildRulesetFromXML(t, memoGroupingXML)
	cl := firstChecklist(t, rs)
	before := take(cl)

	// One matching and one non-matching event, so both the memo-hit and the
	// memo-miss branch of the regex node are exercised.
	rs.EngineCheck(map[string]interface{}{"path": "/api/users", "url": "/api/x"})
	rs.EngineCheck(map[string]interface{}{"path": "/health", "url": "/health"})

	after := take(firstChecklist(t, rs))
	for id, want := range before {
		if got := after[id]; got != want {
			t.Fatalf("node %s was mutated during execution:\n before=%+v\n after =%+v", id, want, got)
		}
	}
}

// The memo lives in a pooled per-event cache. A second event must not observe
// the first event's regex result.
func TestRegexMemoDoesNotLeakAcrossEvents(t *testing.T) {
	rs := buildRulesetFromXML(t, memoGroupingXML)

	if got := rs.EngineCheck(map[string]interface{}{"path": "/api/users", "url": "/api/x"}); len(got) == 0 {
		t.Fatal("expected the first event to match")
	}
	// Without a per-event reset the memo recorded by node "a" would answer for
	// node "b" and this event would match.
	if got := rs.EngineCheck(map[string]interface{}{"path": "/health", "url": "/health"}); len(got) != 0 {
		t.Fatalf("memo leaked a previous event's result, matched %v", got)
	}
}

// wideChecklistXML builds a checklist with n distinct static regex checks, all
// of which are evaluated because the condition is a flat "or" chain.
func wideChecklistXML(n int) string {
	ids := make([]string, n)
	var checks strings.Builder
	for i := 0; i < n; i++ {
		ids[i] = fmt.Sprintf("c%d", i)
		fmt.Fprintf(&checks, `<check id="c%d" type="REGEX" field="path">^/needle%d/</check>`, i, i)
	}
	return fmt.Sprintf(`<root type="DETECTION" name="wide"><rule id="r1"><checklist condition="%s">%s</checklist></rule></root>`,
		strings.Join(ids, " or "), checks.String())
}

// sameWideChecklistXML is wideChecklistXML with cheap substring checks, so the
// per-node execution overhead dominates instead of the regex engine.
func cheapWideChecklistXML(n int) string {
	ids := make([]string, n)
	var checks strings.Builder
	for i := 0; i < n; i++ {
		ids[i] = fmt.Sprintf("c%d", i)
		fmt.Fprintf(&checks, `<check id="c%d" type="INCL" field="path">needle%d</check>`, i, i)
	}
	return fmt.Sprintf(`<root type="DETECTION" name="cheap"><rule id="r1"><checklist condition="%s">%s</checklist></rule></root>`,
		strings.Join(ids, " or "), checks.String())
}

// Isolates the directory-walk cost of the checklist loop: with cheap checks the
// removed CheckNodes copy is a visible share of each node's cost.
func BenchmarkChecklistWideCheapChecks(b *testing.B) {
	rs := buildRulesetFromXML(b, cheapWideChecklistXML(64))
	input := map[string]interface{}{"path": "/health"}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		rs.EngineCheck(input)
	}
}

// Measures the per-node overhead of evaluating a checklist. This is the direct
// proxy for the removed CheckNodes copy: lowering this number is the point of
// indexing the slice instead of ranging by value.
func BenchmarkChecklistWideDistinctChecks(b *testing.B) {
	rs := buildRulesetFromXML(b, wideChecklistXML(64))
	input := map[string]interface{}{"path": "/health"}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		rs.EngineCheck(input)
	}
}

func BenchmarkChecklistDuplicateStaticRegex(b *testing.B) {
	rs := buildRulesetFromXML(b, memoGroupingXML)
	input := map[string]interface{}{"path": "/api/users", "url": "/api/x"}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		rs.EngineCheck(input)
	}
}
