package rules_engine

import (
	"reflect"
	"strings"
	"testing"
)

func TestMaskReplacesFieldsWithoutMutatingInput(t *testing.T) {
	rs := buildRulesetFromXML(t, `<root type="EXCLUDE">
  <rule id="credentials">
    <mask field="request.headers.authorization"/>
    <mask field="session\.token">hidden</mask>
    <mask field="missing"/>
    <mask field="null"/>
  </rule>
  <rule id="message">
    <mask field="message" pattern="(token=)[^&amp;\s]+">$1[REDACTED]</mask>
    <mask field="normal" pattern="secret=\w+"/>
  </rule>
  <rule id="unrelated"/>
</root>`)
	input := map[string]interface{}{
		"request": map[string]interface{}{
			"headers": map[string]interface{}{"authorization": "original", "type": "text"},
		},
		"session.token": 123,
		"message":       "token=first&action=read token=second",
		"normal":        "keep the entire field",
		"null":          nil,
	}
	want := map[string]interface{}{
		"request": map[string]interface{}{
			"headers": map[string]interface{}{"authorization": "[REDACTED]", "type": "text"},
		},
		"session.token": "hidden",
		"message":       "token=[REDACTED]&action=read token=[REDACTED]",
		"normal":        "keep the entire field",
		"null":          nil,
	}
	if got := rs.EngineCheck(input); len(got) != 1 || !reflect.DeepEqual(got[0], want) {
		t.Fatalf("masked output = %#v, want %#v", got, want)
	}
	if input["session.token"] != 123 || input["message"] != "token=first&action=read token=second" ||
		input["request"].(map[string]interface{})["headers"].(map[string]interface{})["authorization"] != "original" {
		t.Fatalf("input was mutated: %#v", input)
	}
}

func TestMaskRunsInRuleOrderWithoutAffectingSiblingDetections(t *testing.T) {
	rs := buildRulesetFromXML(t, `<root type="DETECTION">
  <rule id="masked">
    <check type="EQU" field="token">secret</check>
    <mask field="token"/>
    <check type="EQU" field="token">[REDACTED]</check>
  </rule>
  <rule id="raw">
    <check type="EQU" field="token">secret</check>
  </rule>
</root>`)
	got := rs.EngineCheck(map[string]interface{}{"token": "secret"})
	if len(got) != 2 || got[0]["token"] != "[REDACTED]" || got[1]["token"] != "secret" {
		t.Fatalf("unexpected detection results: %#v", got)
	}
}

func TestMaskRedactsWholeValueWhenSchemaChanges(t *testing.T) {
	rs := buildRulesetFromXML(t, `<root type="EXCLUDE"><rule id="r">
  <mask field="request.headers.authorization"/>
  <mask field="message" pattern="secret=\w+"/>
</rule></root>`)
	input := map[string]interface{}{
		"request": map[string]interface{}{"headers": `{"authorization":"secret"}`},
		"message": []interface{}{"secret=first"},
	}
	got := rs.EngineCheck(input)
	want := map[string]interface{}{
		"request": map[string]interface{}{"headers": "[REDACTED]"},
		"message": "[REDACTED]",
	}
	if len(got) != 1 || !reflect.DeepEqual(got[0], want) {
		t.Fatalf("output with schema drift = %#v, want %#v", got, want)
	}
}

func TestMaskAppliesToAbsenceOutputWithoutModifyingSequenceSnapshot(t *testing.T) {
	rs, err := ParseRuleset([]byte(`<root type="DETECTION"><rule id="r">
  <sequence within="5m" group_by="user">
    <event id="login"><check type="EQU" field="type">login</check></event>
    <event id="mfa"><check type="EQU" field="type">mfa</check></event>
    <condition>login -&gt; !mfa</condition>
  </sequence>
  <mask field="_sequence_events.login.token"/>
</rule></root>`))
	if err != nil {
		t.Fatal(err)
	}
	rule := &rs.Rules[0]
	sequence := (*rule.Queue)[0]
	snapshot := map[string]interface{}{"token": "secret"}
	result := map[string]interface{}{
		"_sequence_events": map[string]interface{}{"login": snapshot},
	}
	got := rs.executePostSequenceOps(rule, sequence.ID, result)
	want := map[string]interface{}{
		"_sequence_events": map[string]interface{}{"login": map[string]interface{}{"token": "[REDACTED]"}},
	}
	if !reflect.DeepEqual(got, want) || snapshot["token"] != "secret" {
		t.Fatalf("absence output = %#v, stored snapshot = %#v", got, snapshot)
	}
}

func TestMaskRejectsInvalidConfiguration(t *testing.T) {
	for _, tc := range []struct{ operation, message string }{
		{`<mask/>`, "mask field is required"},
		{`<mask field="request.headers."/>`, "invalid mask field path"},
		{`<mask field="request..headers"/>`, "invalid mask field path"},
		{`<mask field="log" pattern="["/>`, "invalid mask pattern"},
		{`<mask field="log" pattern=" "/>`, "mask pattern cannot be empty"},
		{`<mask field="log" pattren="token"/>`, "unknown mask attribute"},
		{`<mask field="log" field="other"/>`, "duplicate mask attribute"},
		{`<mask field="log"><value>secret</value></mask>`, "only accepts replacement text"},
		{`<check type="EQU" field="log"><mask field="log"/></check>`, "must be a direct child of <rule>"},
		{`<iterator type="ALL" field="items" variable="it"><check type="EQU" field="it">x</check><mask field="log"/></iterator>`, "must be a direct child of <rule>"},
	} {
		t.Run(tc.message+"/"+tc.operation, func(t *testing.T) {
			raw := "<root type=\"EXCLUDE\">\n<rule id=\"r\">\n" + tc.operation + "\n</rule>\n</root>"
			result, err := ValidateWithDetails("", raw)
			if err != nil || result.IsValid || len(result.Errors) != 1 || result.Errors[0].Line != 3 ||
				!strings.Contains(result.Errors[0].Detail, tc.message) {
				t.Fatalf("expected line 3 %q, got %+v (%v)", tc.message, result, err)
			}
			if err := Verify("", raw); err == nil || !strings.Contains(err.Error(), tc.message) {
				t.Fatalf("publish validation error = %v, want %q", err, tc.message)
			}
		})
	}
}
