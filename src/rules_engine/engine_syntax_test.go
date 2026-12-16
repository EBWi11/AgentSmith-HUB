package rules_engine

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestChecklist_KeywordInsideIdentifier(t *testing.T) {
	rs := buildRulesetFromXML(t, `<root type="DETECTION"><rule id="r1">
  <checklist condition="notice AND NoT (cannot_read)">
    <check id="notice" type="EQU" field="status">ready</check>
    <check id="cannot_read" type="EQU" field="permission">denied</check>
  </checklist>
</rule></root>`)
	for _, tc := range []struct {
		permission string
		want       int
	}{
		{"allowed", 1},
		{"denied", 0},
	} {
		if got := len(rs.EngineCheck(map[string]interface{}{"status": "ready", "permission": tc.permission})); got != tc.want {
			t.Errorf("permission %q: got %d matches, want %d", tc.permission, got, tc.want)
		}
	}
}

func TestValidate_ChecklistRejectsInvalidCondition(t *testing.T) {
	for _, scope := range []struct {
		name, body string
	}{
		{"rule", "%s"},
		{"iterator", `<iterator type="ANY" field="items" variable="it">%s</iterator>`},
		{"event", `<sequence within="1m"><event id="start">%s</event>
          <event id="finish"><check type="EQU" field="status">done</check></event>
          <condition>start -> finish</condition></sequence>`},
	} {
		t.Run(scope.name, func(t *testing.T) {
			for _, condition := range []string{"", "a and", "a a", "a not a", "(a", "a)", "()", "and", "not unknown"} {
				checklist := `<checklist condition="` + condition + `">
  <check id="a" type="EQU" field="status">ready</check>
	</checklist>`
				raw := `<root type="DETECTION"><rule id="r1">` + fmt.Sprintf(scope.body, checklist) + `</rule></root>`
				result, err := ValidateWithDetails("", raw)
				if condition == "not unknown" && !errors.Is(Verify("", raw), ErrUnknownConditionReference) {
					t.Errorf("missing typed validation error for %s", scope.name)
				}
				if err != nil || result.IsValid {
					t.Errorf("condition %q: expected validation error, got %+v, %v", condition, result, err)
				}
			}
		})
	}
}

func TestChecklist_MixedOperatorsKeepLeftAssociativity(t *testing.T) {
	for _, tc := range []struct {
		condition string
		want      int
	}{
		{"a or b and c", 0},
		{"a or (b and c)", 1},
	} {
		rs := buildRulesetFromXML(t, `<root type="DETECTION"><rule id="r1">
  <checklist condition="`+tc.condition+`">
    <check id="a" type="EQU" field="status">ready</check>
    <check id="b" type="EQU" field="status">idle</check>
    <check id="c" type="EQU" field="status">done</check>
  </checklist>
</rule></root>`)
		if got := len(rs.EngineCheck(map[string]interface{}{"status": "ready"})); got != tc.want {
			t.Errorf("condition %q: got %d matches, want %d", tc.condition, got, tc.want)
		}
	}
}

func TestCheck_RegexList(t *testing.T) {
	for _, tc := range []struct {
		name, logic, delimiter, pattern string
		match, miss                     map[string]interface{}
	}{
		{"or", "OR", "[", `^ready$[^done$`, map[string]interface{}{"status": "done"}, map[string]interface{}{"status": "idle"}},
		{"and", "AND", ";", `^ready;done$`, map[string]interface{}{"status": "ready done"}, map[string]interface{}{"status": "ready"}},
		{"dynamic", "OR", ";", `^ready$;_$pattern`, map[string]interface{}{"status": "done", "pattern": "^done$"}, map[string]interface{}{"status": "idle"}},
		{"dynamic empty", "OR", ";", `^ready$;_$pattern`, map[string]interface{}{"status": "ready"}, map[string]interface{}{"status": "idle", "pattern": ""}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := `<root type="DETECTION"><rule id="r1"><check type="REGEX" field="status" logic="` + tc.logic + `" delimiter="` + tc.delimiter + `">` + tc.pattern + `</check></rule></root>`
			rs, err := NewRuleset("", raw, "regex-list")
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(rs.cleanup)
			if len(rs.EngineCheck(tc.match)) != 1 || len(rs.EngineCheck(tc.miss)) != 0 {
				t.Fatal("expected only the first event to match")
			}
		})
	}
}

func TestValidate_RegexListRejectsInvalidOperand(t *testing.T) {
	raw := `<root type="DETECTION"><rule id="r1">
  <check type="REGEX" field="status" logic="OR" delimiter="|">^ready$|[|]</check>
</rule></root>`
	result, err := ValidateWithDetails("", raw)
	if err != nil || result.IsValid {
		t.Fatalf("expected the invalid regex operand to fail validation, got %+v, %v", result, err)
	}
}

func TestCheck_DynamicReferenceDistinguishesMissingAndEmpty(t *testing.T) {
	rs := buildRulesetFromXML(t, `<root type="DETECTION"><rule id="r1">
  <check type="INCL" field="status" logic="OR" delimiter=";">_$expected;ready</check>
</rule></root>`)
	for _, tc := range []struct {
		name string
		data map[string]interface{}
		want int
	}{
		{"missing", map[string]interface{}{"status": "idle"}, 0},
		{"null", map[string]interface{}{"status": "idle", "expected": nil}, 0},
		{"empty", map[string]interface{}{"status": "idle", "expected": ""}, 1},
		{"other branch", map[string]interface{}{"status": "ready"}, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := len(rs.EngineCheck(tc.data)); got != tc.want {
				t.Fatalf("got %d matches, want %d", got, tc.want)
			}
		})
	}
}

func TestIterator_DynamicReferenceUsesCurrentItem(t *testing.T) {
	rs := buildRulesetFromXML(t, `<root type="DETECTION"><rule id="r1">
  <iterator type="ANY" field="items" variable="it">
    <check type="EQU" field="it.actual">_$it.expected</check>
  </iterator>
</rule></root>`)
	data := map[string]interface{}{"items": []map[string]interface{}{
		{"actual": "a", "expected": "b"},
		{"actual": "c", "expected": "c"},
	}}
	if got := len(rs.EngineCheck(data)); got != 1 {
		t.Fatalf("got %d matches, want 1", got)
	}
}

func TestThreshold_CLASSIFY_RepeatedValueAtBoundary(t *testing.T) {
	rs := buildThresholdRuleset(t, `<root type="DETECTION"><rule id="r1">
  <threshold group_by="user" range="1m" local_cache="true" count_type="CLASSIFY" count_field="value">1</threshold>
</rule></root>`)
	for i, value := range []string{"first", "first", "second", "second"} {
		want := i == 2
		if got := len(rs.EngineCheck(map[string]interface{}{"user": "same", "value": value})) > 0; got != want {
			t.Errorf("event %d: got match %t, want %t", i+1, got, want)
		}
	}
}

func TestCheck_BundledSubstringAliases(t *testing.T) {
	raw := `<root type="DETECTION"><rule id="r1">
  <check type="EXCL" field="name">prefix</check>
  <check type="CONTAINS" field="name">other</check>
</rule></root>`
	rs, err := NewRuleset("", raw, "excl")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(rs.cleanup)
	if len(rs.EngineCheck(map[string]interface{}{"name": "prefix-other"})) != 0 ||
		len(rs.EngineCheck(map[string]interface{}{"name": "unrelated"})) != 0 ||
		len(rs.EngineCheck(map[string]interface{}{"name": "other-name"})) != 1 ||
		len(rs.EngineCheck(map[string]interface{}{})) != 0 {
		t.Fatal("expected a match only when the field contains the required substring and excludes the other")
	}
}

func TestCheck_LogicAttributeAcceptsDocumentedLowerCase(t *testing.T) {
	raw := `<root type="DETECTION"><rule id="r1">
  <check type="INCL" field="status" logic="or" delimiter="|">ready|done</check>
  <check type="INCL" field="tags" logic="and" delimiter=",">first,second</check>
</rule></root>`
	rs, err := NewRuleset("", raw, "lower-case-logic")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(rs.cleanup)
	if len(rs.EngineCheck(map[string]interface{}{"status": "done", "tags": "first,second"})) != 1 ||
		len(rs.EngineCheck(map[string]interface{}{"status": "done", "tags": "first"})) != 0 {
		t.Fatal("expected both tag checks and either status check to match")
	}
}

func TestVerify_UsesFileContentForDetailedValidation(t *testing.T) {
	path := filepath.Join(t.TempDir(), "rules.xml")
	const valid = `<root type="DETECTION"><rule id="r1"><check type="EQU" field="status">ready</check></rule></root>`
	const invalid = `<root type="DETECTION"><rule id="r1"><check type="EQU">ready</check></rule></root>`
	if err := os.WriteFile(path, []byte(invalid), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Verify(path, valid); err == nil {
		t.Fatal("expected file validation to report the missing field")
	}
	if err := os.WriteFile(path, []byte(valid), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Verify(path, invalid); err != nil {
		t.Fatalf("expected the valid file to pass: %v", err)
	}
}

func TestUnknownChecklistReferenceLocation(t *testing.T) {
	raw := `<root type='DETECTION'>
<rule id='legacy'>
  <checklist condition="a"><check id="a" type="EQU" field="status">ready</check></checklist>
  <!-- multiline
       comment -->
  <checklist condition="not a"><check id="b" type="EQU" field="status">ready</check></checklist>
</rule></root>`
	err := Verify("", raw)
	if !errors.Is(err, ErrUnknownConditionReference) || !strings.Contains(err.Error(), `"a" (rule "legacy", line 6)`) {
		t.Fatalf("expected location of second checklist, got %v", err)
	}
	if err := Verify("", strings.Replace(raw, "not a", "not b", 1)); err != nil {
		t.Fatal(err)
	}
}
