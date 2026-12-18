package rules_engine

import (
	"slices"
	"strings"
	"testing"
)

// helper to build and run a ruleset against data
func buildRulesetFromXML(tb testing.TB, xml string) *Ruleset {
	tb.Helper()
	verifyEngineFixture(tb, xml)
	rs, err := ParseRuleset([]byte(xml))
	if err != nil {
		tb.Fatalf("ParseRuleset error: %v", err)
	}
	rs.RulesetID = "TEST.RS"
	if err := RulesetBuild(rs); err != nil {
		tb.Fatalf("RulesetBuild error: %v", err)
	}
	rs.SetTestMode()
	return rs
}

func TestIterator_ANY_PrimitiveArray(t *testing.T) {
	xml := `
<root type="DETECTION" name="iter-any">
  <rule id="r1" name="r1">
    <iterator type="ANY" field="arr" variable="it">
      <check type="INCL" field="it" >a</check>
    </iterator>
  </rule>
 </root>`

	rs := buildRulesetFromXML(t, xml)
	data := map[string]interface{}{
		"arr": []interface{}{"x", "abc", "y"},
	}
	out := rs.EngineCheck(data)
	if len(out) != 1 {
		t.Fatalf("expected 1 match for ANY, got %d", len(out))
	}
}

func TestIterator_ALL_ObjectArray(t *testing.T) {
	xml := `
<root type="DETECTION" name="iter-all">
  <rule id="r1" name="r1">
    <iterator type="ALL" field="items" variable="it">
      <check type="NOTNULL" field="it.value" />
    </iterator>
  </rule>
 </root>`

	rs := buildRulesetFromXML(t, xml)
	data := map[string]interface{}{
		"items": []interface{}{
			map[string]interface{}{"value": "a"},
			map[string]interface{}{"value": "b"},
		},
	}
	out := rs.EngineCheck(data)
	if len(out) != 1 {
		t.Fatalf("expected 1 match for ALL, got %d", len(out))
	}
}

func TestIterator_VariableValidation(t *testing.T) {
	// invalid variable starting with reserved prefix _$
	xml := `
<root type="DETECTION" name="iter-bad-var">
  <rule id="r1" name="r1">
    <iterator type="ANY" field="arr" variable="_$bad">
      <check type="NOTNULL" field="it" />
    </iterator>
  </rule>
 </root>`

	if _, err := ParseRuleset([]byte(xml)); err == nil {
		t.Fatalf("expected ParseRuleset to fail due to invalid iterator variable name")
	}
}

func TestIterator_ChecklistInsideIterator(t *testing.T) {
	xml := `
<root type="DETECTION" name="iter-cl">
  <rule id="r1" name="r1">
    <iterator type="ANY" field="items" variable="it">
      <checklist>
        <check id="n1" type="INCL" field="it.value">x</check>
        <check id="n2" type="NOTNULL" field="it.value" />
      </checklist>
    </iterator>
  </rule>
 </root>`

	rs := buildRulesetFromXML(t, xml)
	data := map[string]interface{}{
		"items": []interface{}{
			map[string]interface{}{"value": "x"},
			map[string]interface{}{"value": "z"},
		},
	}
	out := rs.EngineCheck(data)
	if len(out) != 1 {
		t.Fatalf("expected 1 match for checklist inside iterator (ANY), got %d", len(out))
	}
}

const auditIteratorRule = `<root type="DETECTION">
<rule id="ID-003" name="Container Escape - Create privileged container">
  <check type="EQU" field="objectRef.resource">pods</check>
  <check type="EQU" field="verb" logic="OR" delimiter="|">create|update</check>
  <checklist condition="container_privileged or pod_privileged or init_privileged">
    <iterator type="ANY" field="requestObject.spec.containers" variable="container">
      <check id="container_privileged" type="EQU" field="container.securityContext.privileged">true</check>
    </iterator>
    <check id="pod_privileged" type="EQU" field="requestObject.spec.securityContext.privileged">true</check>
    <iterator type="ANY" field="requestObject.spec.initContainers" variable="initContainer">
      <check id="init_privileged" type="EQU" field="initContainer.securityContext.privileged">true</check>
    </iterator>
  </checklist>
  <check type="NI" field="objectRef.namespace">kube-system</check>
  <append field="rule_id">ID-003</append>
</rule>
</root>`

func TestChecklistIteratorAuditBranches(t *testing.T) {
	if err := Verify("", auditIteratorRule); err != nil {
		t.Fatal(err)
	}
	rs := buildRulesetFromXML(t, auditIteratorRule)
	rule := &rs.Rules[0]
	for _, field := range []string{"requestObject.spec.containers", "requestObject.spec.initContainers"} {
		if !slices.Contains(rule.HitFields, field) {
			t.Fatalf("missing hit field %s: %v", field, rule.HitFields)
		}
	}
	for _, op := range *rule.Queue {
		if op.Type == T_Iterator {
			t.Fatal("nested iterator also queued as a mandatory rule operation")
		}
	}
	for _, cl := range rule.ChecklistMap {
		if len(cl.ConditionAST.IndexedIDs) != 3 {
			t.Fatal("iterator operands missing from compiled condition")
		}
	}
	type obj = map[string]any
	yes := obj{"securityContext": obj{"privileged": true}}
	no := obj{"securityContext": obj{"privileged": false}}
	for _, tc := range []struct {
		name            string
		spec            obj
		verb, namespace string
		want            int
	}{
		{"second container", obj{"containers": []any{no, yes}}, "create", "default", 1},
		{"pod alone", yes, "update", "default", 1},
		{"init alone", obj{"containers": []any{}, "initContainers": []any{yes}}, "create", "default", 1},
		{"both arrays", obj{"containers": []any{yes}, "initContainers": []any{yes}}, "create", "default", 1},
		{"none", obj{"containers": []any{no}, "initContainers": []any{no}}, "create", "default", 0},
		{"absent", obj{}, "create", "default", 0},
		{"earlier guard", yes, "delete", "default", 0},
		{"later guard", yes, "create", "kube-system", 0},
	} {
		data := obj{"objectRef": obj{"resource": "pods", "namespace": tc.namespace}, "verb": tc.verb, "requestObject": obj{"spec": tc.spec}}
		got := rs.EngineCheck(data)
		if len(got) != tc.want || (tc.want == 1 && got[0]["rule_id"] != "ID-003") {
			t.Errorf("%s: got %#v", tc.name, got)
		}
	}
}

func TestChecklistIteratorScopes(t *testing.T) {
	const iter = `<iterator type="ALL" field="items" variable="it"><check id="ready" type="EQU" field="it">ok</check></iterator>`
	const direct = `<check id="enabled" type="EQU" field="enabled">true</check>`
	wrap := func(condition, body string) string {
		return `<root type="DETECTION"><rule id="r"><checklist condition="` + condition + `">` + body + `</checklist></rule></root>`
	}
	for _, tc := range []struct{ expr, body string }{
		{"ready", iter + iter},
		{"ready", iter + strings.Replace(direct, "enabled", "ready", 1)},
		{"ready", iter + `<threshold id="ready" group_by="uid" range="60s" local_cache="true">2</threshold>`},
		{"enabled or unknown", direct + iter},
		{"enabled or ready", direct + strings.Replace(iter, "</iterator>", `<check type="EQU" field="it">more</check></iterator>`, 1)},
	} {
		if err := Verify("", wrap(tc.expr, tc.body)); err == nil {
			t.Fatalf("accepted ambiguous or missing operand %q in %s", tc.expr, tc.body)
		}
	}
	for _, tc := range []struct {
		expr, body        string
		all, mixed, empty int
	}{
		{"ready", iter, 1, 0, 0},
		{"enabled and not ready", iter + direct, 0, 1, 1},
		// A legacy iterator not referenced in the expression remains a required guard.
		{"enabled", iter + direct, 1, 0, 0},
	} {
		raw := wrap(tc.expr, tc.body)
		if err := Verify("", raw); err != nil {
			t.Fatal(err)
		}
		rs := buildRulesetFromXML(t, raw)
		for _, indexed := range []bool{true, false} {
			if !indexed {
				for _, cl := range rs.Rules[0].ChecklistMap {
					cl.ConditionAST.IndexedIDs = nil
				}
			}
			for i, items := range [][]string{{"ok", "ok"}, {"ok", "bad"}, {}} {
				got := rs.EngineCheck(map[string]any{"items": items, "enabled": true})
				if len(got) != []int{tc.all, tc.mixed, tc.empty}[i] {
					t.Errorf("condition=%s indexed=%v items=%v hits=%d", tc.expr, indexed, items, len(got))
				}
			}
		}
	}
}
