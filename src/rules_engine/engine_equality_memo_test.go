package rules_engine

// The equality memo lets sibling rules that restate the same
// "field in (constant list)" question answer from one scan per event.
//
// These tests pin the grouping rules and prove the memo never changes a result.

import (
	"reflect"
	"testing"
)

func TestEqualityMemoKeyGrouping(t *testing.T) {
	rs := buildRulesetFromXML(t, `
<root type="DETECTION" name="eq-memo">
  <rule id="r1">
    <checklist condition="same_a">
      <check id="same_a" type="EQU" field="key" logic="OR" delimiter=",">a,b,c</check>
    </checklist>
  </rule>
  <rule id="r2">
    <checklist condition="same_b">
      <check id="same_b" type="EQU" field="key" logic="OR" delimiter=",">a,b,c</check>
    </checklist>
  </rule>
  <rule id="r3">
    <checklist condition="other_field">
      <check id="other_field" type="EQU" field="other" logic="OR" delimiter=",">a,b,c</check>
    </checklist>
  </rule>
  <rule id="r4">
    <checklist condition="other_list">
      <check id="other_list" type="EQU" field="key" logic="OR" delimiter=",">a,b,d</check>
    </checklist>
  </rule>
  <rule id="r5">
    <checklist condition="case_fold">
      <check id="case_fold" type="NCS_EQU" field="key" logic="OR" delimiter=",">a,b,c</check>
    </checklist>
  </rule>
  <rule id="r6">
    <checklist condition="other_delimiter">
      <check id="other_delimiter" type="EQU" field="key" logic="OR" delimiter="|">a|b|c</check>
    </checklist>
  </rule>
</root>`)

	keys := make(map[string]string)
	for _, rule := range rs.Rules {
		for _, cl := range rule.ChecklistMap {
			for i := range cl.CheckNodes {
				keys[cl.CheckNodes[i].ID] = cl.CheckNodes[i].valueMemoKey
			}
		}
	}
	if len(keys) != 6 {
		t.Fatalf("expected 6 checks, got %v", keys)
	}

	// Only the two identical EQU checks form a group.
	if keys["same_a"] == "" || keys["same_a"] != keys["same_b"] {
		t.Fatalf("identical EQU checks must share a slot: %q vs %q", keys["same_a"], keys["same_b"])
	}
	// The slot keys on the parsed candidate list, not on how it was spelled, so
	// the same candidates written with another delimiter join the group.
	if keys["other_delimiter"] != keys["same_a"] {
		t.Fatalf("equal candidate lists must share a slot regardless of delimiter: %q vs %q",
			keys["other_delimiter"], keys["same_a"])
	}
	for _, id := range []string{"other_field", "other_list", "case_fold"} {
		if keys[id] != "" {
			t.Fatalf("%s must not be memoised, got %q", id, keys[id])
		}
	}
}

func TestEqualityMemoSkipsDynamicCandidates(t *testing.T) {
	rs := buildRulesetFromXML(t, `
<root type="DETECTION" name="eq-dynamic">
  <rule id="r1">
    <checklist condition="dyn_a">
      <check id="dyn_a" type="EQU" field="key" logic="OR" delimiter=",">a,_$expected</check>
    </checklist>
  </rule>
  <rule id="r2">
    <checklist condition="dyn_b">
      <check id="dyn_b" type="EQU" field="key" logic="OR" delimiter=",">a,_$expected</check>
    </checklist>
  </rule>
</root>`)

	for _, rule := range rs.Rules {
		for _, cl := range rule.ChecklistMap {
			for i := range cl.CheckNodes {
				if key := cl.CheckNodes[i].valueMemoKey; key != "" {
					t.Fatalf("candidate list with a _$ reference must not be memoised, got %q", key)
				}
			}
		}
	}
}

const equalityMemoXML = `
<root type="DETECTION" name="eq-semantics">
  <rule id="allow">
    <checklist condition="allow_list">
      <check id="allow_list" type="EQU" field="key" logic="OR" delimiter=",">10.0.0.1,10.0.0.2,10.0.0.3</check>
    </checklist>
    <append field="signal">allow</append>
  </rule>
  <rule id="block">
    <checklist condition="not allow_list and block_list">
      <check id="allow_list" type="EQU" field="key" logic="OR" delimiter=",">10.0.0.1,10.0.0.2,10.0.0.3</check>
      <check id="block_list" type="EQU" field="key" logic="OR" delimiter=",">172.16.0.1,172.16.0.2</check>
    </checklist>
    <append field="signal">block</append>
  </rule>
  <rule id="folded">
    <checklist condition="folded_list">
      <check id="folded_list" type="NCS_EQU" field="key" logic="OR" delimiter=",">MiXeD.SS,ſ</check>
    </checklist>
    <append field="signal">folded</append>
  </rule>
</root>`

// Solve the same inputs with and without the memo and require identical output.
func TestEqualityMemoMatchesUnmemoisedRun(t *testing.T) {
	memoised := buildRulesetFromXML(t, equalityMemoXML)
	plain := buildRulesetFromXML(t, equalityMemoXML)
	walkChecks(plain.Rules, func(node *CheckNodes) { node.valueMemoKey = "" })

	inputs := []map[string]interface{}{
		{"key": "10.0.0.1"},
		{"key": "10.0.0.3"},
		{"key": "172.16.0.1"},
		{"key": "172.16.0.2"},
		{"key": "192.168.1.1"},
		{"key": ""},
		{"key": nil},
		{},
		{"key": "10.0.0.1 "},
		{"key": "MiXeD.SS"},
		{"key": "mixed.ss"},
		{"key": "ſ"},
		{"key": "SS"},
		{"key": 10},
	}

	for i, input := range inputs {
		got := memoised.EngineCheck(cloneEventForReplay(input))
		want := plain.EngineCheck(cloneEventForReplay(input))
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("input %d (%v): memoised result differs\n got=%v\nwant=%v", i, input, got, want)
		}
	}
}

// The memo lives in a per-event cache; a second event must not see the first
// event's verdict.
func TestEqualityMemoDoesNotLeakAcrossEvents(t *testing.T) {
	rs := buildRulesetFromXML(t, equalityMemoXML)

	first := rs.EngineCheck(map[string]interface{}{"key": "10.0.0.1"})
	if len(first) != 1 || first[0]["signal"] != "allow" {
		t.Fatalf("expected the first event to be allowed, got %v", first)
	}

	// Same field value repeated must stay allowed (cache hit), a different one
	// must not inherit the previous verdict.
	second := rs.EngineCheck(map[string]interface{}{"key": "10.0.0.1"})
	if len(second) != 1 || second[0]["signal"] != "allow" {
		t.Fatalf("expected the repeat to be allowed, got %v", second)
	}
	third := rs.EngineCheck(map[string]interface{}{"key": "192.168.1.1"})
	if len(third) != 0 {
		t.Fatalf("verdict leaked across events: %v", third)
	}
}
