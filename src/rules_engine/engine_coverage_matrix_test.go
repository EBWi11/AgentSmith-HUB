package rules_engine

// Systematic coverage of the rules engine surface: every comparison type, the
// multi-value operators, checklist condition syntax and precedence, the order in
// which checks and operations run, rule-level result shape, and validation
// errors.
//
// Expectations here are characterisation: where the engine's behaviour is
// surprising (for example EQU folding case) the test records it deliberately.

import (
	"strings"
	"testing"
)

func xmlEscape(s string) string {
	s = strings.ReplaceAll(s, "&", "&amp;")
	s = strings.ReplaceAll(s, "<", "&lt;")
	return strings.ReplaceAll(s, ">", "&gt;")
}

// singleCheck reports whether one check of the given type matches input.
func singleCheck(t *testing.T, typ, field, value string, input map[string]interface{}) bool {
	t.Helper()
	xml := `<root type="DETECTION" name="t"><rule id="r"><check type="` + typ +
		`" field="` + field + `">` + xmlEscape(value) + `</check></rule></root>`
	rs := buildRulesetFromXML(t, xml)
	return len(rs.EngineCheck(input)) > 0
}

func TestCheckTypesMatchAndMiss(t *testing.T) {
	cases := []struct {
		typ, value string
		input      map[string]interface{}
		want       bool
	}{
		// Equality folds case in this engine, for both EQU and NCS_EQU.
		{"EQU", "abc", map[string]interface{}{"k": "abc"}, true},
		{"EQU", "abc", map[string]interface{}{"k": "ABC"}, true},
		{"EQU", "abc", map[string]interface{}{"k": "abcd"}, false},
		{"NCS_EQU", "abc", map[string]interface{}{"k": "AbC"}, true},
		{"NEQ", "abc", map[string]interface{}{"k": "xyz"}, true},
		{"NEQ", "abc", map[string]interface{}{"k": "ABC"}, false},
		{"NCS_NEQ", "abc", map[string]interface{}{"k": "xyz"}, true},

		// Substring.
		{"INCL", "b", map[string]interface{}{"k": "abc"}, true},
		{"INCL", "z", map[string]interface{}{"k": "abc"}, false},
		{"NI", "z", map[string]interface{}{"k": "abc"}, true},
		{"NI", "b", map[string]interface{}{"k": "abc"}, false},
		{"NCS_INCL", "B", map[string]interface{}{"k": "abc"}, true},
		{"NCS_NI", "Z", map[string]interface{}{"k": "abc"}, true},

		// Prefix / suffix, case sensitive and folded.
		{"START", "ab", map[string]interface{}{"k": "abc"}, true},
		{"START", "bc", map[string]interface{}{"k": "abc"}, false},
		{"NSTART", "bc", map[string]interface{}{"k": "abc"}, true},
		{"NCS_START", "AB", map[string]interface{}{"k": "abc"}, true},
		{"NCS_NSTART", "BC", map[string]interface{}{"k": "abc"}, true},
		{"END", "bc", map[string]interface{}{"k": "abc"}, true},
		{"END", "ab", map[string]interface{}{"k": "abc"}, false},
		{"NEND", "ab", map[string]interface{}{"k": "abc"}, true},
		{"NCS_END", "BC", map[string]interface{}{"k": "abc"}, true},
		{"NCS_NEND", "AB", map[string]interface{}{"k": "abc"}, true},

		// Regex uses the Rust engine.
		{"REGEX", `^a.c$`, map[string]interface{}{"k": "abc"}, true},
		{"REGEX", `^a.c$`, map[string]interface{}{"k": "abcd"}, false},
		{"REGEX", `\d{3}`, map[string]interface{}{"k": "port 443"}, true},

		// Presence. Both trim before testing, so whitespace-only values count as null.
		{"ISNULL", "", map[string]interface{}{"k": ""}, true},
		// The check path trims before testing, unlike the raw ISNULL predicate
		// (which is an exact empty-string test). Recorded deliberately.
		{"ISNULL", "", map[string]interface{}{"k": " "}, true},
		{"ISNULL", "", map[string]interface{}{"k": "x"}, false},
		{"NOTNULL", "", map[string]interface{}{"k": "x"}, true},
		{"NOTNULL", "", map[string]interface{}{"k": "   "}, false},
		{"NOTNULL", "", map[string]interface{}{"k": ""}, false},

		// Numeric comparison. Non-numeric input never matches.
		{"MT", "10", map[string]interface{}{"k": "11"}, true},
		{"MT", "10", map[string]interface{}{"k": "9"}, false},
		{"LT", "10", map[string]interface{}{"k": "9"}, true},
		{"LT", "10", map[string]interface{}{"k": "11"}, false},
		{"MT", "10", map[string]interface{}{"k": "abc"}, false},
		{"LT", "10", map[string]interface{}{"k": "abc"}, false},
	}

	for _, tc := range cases {
		got := singleCheck(t, tc.typ, "k", tc.value, tc.input)
		if got != tc.want {
			t.Errorf("%s(%q, %v) = %t, want %t", tc.typ, tc.value, tc.input["k"], got, tc.want)
		}
	}
}

// An empty operand matches everything for the string operators.
func TestCheckEmptyOperandAlwaysMatches(t *testing.T) {
	for _, typ := range []string{"INCL", "START", "END"} {
		if !singleCheck(t, typ, "k", "", map[string]interface{}{"k": "anything"}) {
			t.Errorf("%s with an empty operand must match", typ)
		}
	}
}

// A missing field never matches, whatever the operator.
func TestCheckMissingFieldNeverMatches(t *testing.T) {
	for _, typ := range []string{"EQU", "INCL", "START", "END", "REGEX", "NOTNULL", "MT"} {
		if singleCheck(t, typ, "k", "x", map[string]interface{}{}) {
			t.Errorf("%s must not match when the field is absent", typ)
		}
	}
}

func TestCheckMultiValueLogic(t *testing.T) {
	build := func(logic string) *Ruleset {
		return buildRulesetFromXML(t, `
<root type="DETECTION" name="multi">
  <rule id="r">
    <check type="EQU" field="k" logic="`+logic+`" delimiter=",">a,b,c</check>
  </rule>
</root>`)
	}

	or := build("OR")
	if len(or.EngineCheck(map[string]interface{}{"k": "b"})) != 1 {
		t.Error("OR: a single candidate match must satisfy the check")
	}
	if len(or.EngineCheck(map[string]interface{}{"k": "z"})) != 0 {
		t.Error("OR: no candidate match must fail the check")
	}

	and := build("AND")
	if len(and.EngineCheck(map[string]interface{}{"k": "b"})) != 0 {
		t.Error("AND: one candidate match is not enough")
	}
}

// Condition syntax: and / or / not, with parentheses overriding precedence.
func TestChecklistConditionOperators(t *testing.T) {
	build := func(condition string) *Ruleset {
		return buildRulesetFromXML(t, `
<root type="DETECTION" name="cond">
  <rule id="r">
    <checklist condition="`+condition+`">
      <check id="a" type="EQU" field="a">1</check>
      <check id="b" type="EQU" field="b">1</check>
      <check id="c" type="EQU" field="c">1</check>
    </checklist>
  </rule>
</root>`)
	}
	yes := map[string]interface{}{"a": "1", "b": "1", "c": "1"}
	no := map[string]interface{}{"a": "0", "b": "0", "c": "0"}
	mixed := map[string]interface{}{"a": "1", "b": "0", "c": "0"}

	cases := []struct {
		condition string
		input     map[string]interface{}
		want      bool
	}{
		{"a", yes, true},
		{"a", no, false},
		{"not a", no, true},
		{"not a", yes, false},
		{"a and b", yes, true},
		{"a and b", mixed, false},
		{"a or b", mixed, true},
		{"a or b", no, false},
		{"a and b or c", mixed, false},
		{"a and (b or c)", mixed, false},
		{"(a or b) and not c", map[string]interface{}{"a": "1", "b": "0", "c": "0"}, true},
		{"not (a or b)", no, true},
		{"not (a or b)", mixed, false},
	}
	for _, tc := range cases {
		got := len(build(tc.condition).EngineCheck(tc.input)) > 0
		if got != tc.want {
			t.Errorf("condition %q with %v = %t, want %t", tc.condition, tc.input, got, tc.want)
		}
	}
}

// A checklist without a condition is an implicit AND and short-circuits in cost
// order: presence checks, then cheap comparisons, then regex, then plugins.
func TestImplicitAndOrdersChecksByCost(t *testing.T) {
	rs := buildRulesetFromXML(t, `
<root type="DETECTION" name="order">
  <rule id="r">
    <checklist>
      <check id="rx" type="REGEX" field="k">^x</check>
      <check id="presence" type="NOTNULL" field="k"></check>
      <check id="cheap" type="EQU" field="k">x</check>
    </checklist>
  </rule>
</root>`)

	cl := firstChecklist(t, rs)
	got := []string{cl.CheckNodes[0].ID, cl.CheckNodes[1].ID, cl.CheckNodes[2].ID}
	want := []string{"presence", "cheap", "rx"}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("evaluation order = %v, want %v", got, want)
		}
	}

	if len(rs.EngineCheck(map[string]interface{}{"k": "x"})) != 1 {
		t.Error("all three checks should pass for k=x")
	}
	if len(rs.EngineCheck(map[string]interface{}{"k": ""})) != 0 {
		t.Error("presence must fail first for an empty value")
	}
}

// Operations run in document order, so an append can feed a later check and a
// mask can operate on a value an earlier append produced.
func TestOperationsRunInDocumentOrder(t *testing.T) {
	rs := buildRulesetFromXML(t, `
<root type="DETECTION" name="flow">
  <rule id="r">
    <append field="copy">_$src</append>
    <check type="EQU" field="copy">original</check>
    <append field="tag">seen</append>
    <mask field="copy">[HIDDEN]</mask>
  </rule>
</root>`)

	results := rs.EngineCheck(map[string]interface{}{"src": "original"})
	if len(results) != 1 {
		t.Fatalf("expected one result, got %d", len(results))
	}
	got := results[0]
	if got["tag"] != "seen" {
		t.Errorf("append should have written tag, got %v", got["tag"])
	}
	if got["copy"] != "[HIDDEN]" {
		t.Errorf("mask should run after the appends, got %v", got["copy"])
	}
	if got["src"] != "original" {
		t.Errorf("the source field must be untouched, got %v", got["src"])
	}
}

// A detection rule emits one result per matching rule, in rule order; a
// non-matching rule emits nothing.
func TestDetectionResultShapeAndRuleOrder(t *testing.T) {
	rs := buildRulesetFromXML(t, `
<root type="DETECTION" name="shape">
  <rule id="first"><check type="INCL" field="k">a</check></rule>
  <rule id="second"><check type="INCL" field="k">z</check></rule>
  <rule id="third"><check type="INCL" field="k">b</check></rule>
</root>`)

	results := rs.EngineCheck(map[string]interface{}{"k": "ab"})
	if len(results) != 2 {
		t.Fatalf("expected 2 matching rules, got %d", len(results))
	}
	if results[0][HitRuleIdFieldName] != "TEST.RS.first" || results[1][HitRuleIdFieldName] != "TEST.RS.third" {
		t.Fatalf("results must follow rule order, got %v then %v",
			results[0][HitRuleIdFieldName], results[1][HitRuleIdFieldName])
	}
}

func TestMaskBehaviour(t *testing.T) {
	build := func(attrs, body string) *Ruleset {
		return buildRulesetFromXML(t, `
<root type="DETECTION" name="m">
  <rule id="r"><mask `+attrs+`>`+body+`</mask></rule>
</root>`)
	}

	// Default replacement when the body is empty.
	rs := build(`field="k" pattern="\d+"`, "")
	if got := rs.EngineCheck(map[string]interface{}{"k": "a1b2"})[0]["k"]; got != "a[REDACTED]b[REDACTED]" {
		t.Errorf("default replacement: got %v", got)
	}

	// No match leaves the value untouched.
	if got := rs.EngineCheck(map[string]interface{}{"k": "abc"})[0]["k"]; got != "abc" {
		t.Errorf("no match should pass through, got %v", got)
	}

	// Nested path.
	rsNested := build(`field="outer.inner" pattern="x"`, "Y")
	got := rsNested.EngineCheck(map[string]interface{}{"outer": map[string]interface{}{"inner": "axb"}})
	if got[0]["outer"].(map[string]interface{})["inner"] != "aYb" {
		t.Errorf("nested mask failed: %v", got[0]["outer"])
	}
}

// Dynamic "$_" references resolve against the event, and a missing one leaves an
// empty value rather than failing the rule.
func TestDynamicRawReferences(t *testing.T) {
	rs := buildRulesetFromXML(t, `
<root type="DETECTION" name="dyn">
  <rule id="r">
    <append field="joined">prefix-_$src</append>
    <append field="missing">_$nope</append>
  </rule>
</root>`)

	got := rs.EngineCheck(map[string]interface{}{"src": "value"})[0]
	if got["joined"] != "prefix-value" {
		t.Errorf("dynamic reference not resolved: %v", got["joined"])
	}
	if v, ok := got["missing"]; ok && v != "" && v != "_$nope" {
		t.Errorf("missing reference produced %v", v)
	}
}

// Syntax errors are rejected at build time.
func TestValidationRejectsInvalidRulesets(t *testing.T) {
	cases := []struct {
		name, xml, want string
	}{
		{"unknown root type", `<root type="OTHER" name="x"></root>`, "root type"},
		{"rule without id", `<root type="DETECTION" name="x"><rule></rule></root>`, "rule id"},
		{"unknown check type", `<root type="DETECTION" name="x"><rule id="r"><check type="NOPE" field="k">1</check></rule></root>`, "check type"},
		{"check without field", `<root type="DETECTION" name="x"><rule id="r"><check type="EQU">1</check></rule></root>`, "field"},
		{"bad delimiter", `<root type="DETECTION" name="x"><rule id="r"><check type="EQU" field="k" logic="OR" delimiter=",">single</check></rule></root>`, "delimiter"},
		{"unknown condition id", `<root type="DETECTION" name="x"><rule id="r"><checklist condition="a and zz"><check id="a" type="EQU" field="k">1</check></checklist></rule></root>`, "condition"},
		{"mask outside rule", `<root type="DETECTION" name="x"><mask field="k">x</mask></root>`, "mask"},
		{"mask without field", `<root type="DETECTION" name="x"><rule id="r"><mask pattern="x">y</mask></rule></root>`, "mask"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := verifyAndLoad(t, tc.xml); err == nil || !strings.Contains(strings.ToLower(err.Error()), tc.want) {
				t.Fatalf("expected a build error mentioning %q, got %v", tc.want, err)
			}
		})
	}
}

// Iterators apply their inner checks to each element and aggregate ANY/ALL.
func TestIteratorAnyAll(t *testing.T) {
	build := func(kind string) *Ruleset {
		return buildRulesetFromXML(t, `
<root type="DETECTION" name="it">
  <rule id="r">
    <iterator type="`+kind+`" field="items" variable="it">
      <check type="EQU" field="it.v">7</check>
    </iterator>
  </rule>
</root>`)
	}
	items := map[string]interface{}{"items": []interface{}{
		map[string]interface{}{"v": 2},
		map[string]interface{}{"v": 7},
	}}

	if len(build("ANY").EngineCheck(items)) != 1 {
		t.Error("ANY should match when one element matches")
	}
	if len(build("ALL").EngineCheck(items)) != 0 {
		t.Error("ALL must not match when only one element matches")
	}
	all := map[string]interface{}{"items": []interface{}{
		map[string]interface{}{"v": 7},
		map[string]interface{}{"v": 7},
	}}
	if len(build("ALL").EngineCheck(all)) != 1 {
		t.Error("ALL should match when every element matches")
	}
}
