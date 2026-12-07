package rules_engine

import (
	"strings"
	"testing"
)

func TestBase64BuiltinsInRuleset(t *testing.T) {
	raw := `<root name="base64" type="DETECTION">
  <rule id="offset">
    <check type="PLUGIN">base64OffsetContains(message, "marker")</check>
  </rule>
  <rule id="wide_offset">
    <check type="PLUGIN">base64OffsetContains(payload, "A🙂", "rawurl", "wide")</check>
  </rule>
  <rule id="decode">
    <append type="PLUGIN" field="decoded">base64Decode(payload, "rawurl", "wide")</append>
    <check type="EQU" field="decoded">A🙂</check>
    <append type="PLUGIN" field="encoded">base64Encode(decoded, "url", "utf16")</append>
  </rule>
</root>`
	rs, err := NewRuleset("", raw, "base64")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(rs.cleanup)
	input := map[string]interface{}{
		"message": "payload=eG1hcmtlcmVuZA==;",
		"payload": "QQA92ELe",
	}
	matches := rs.EngineCheck(input)
	byRule := make(map[interface{}]map[string]interface{}, len(matches))
	for _, match := range matches {
		byRule[match[HitRuleIdFieldName]] = match
	}
	if len(matches) != 3 || byRule["base64.offset"] == nil || byRule["base64.wide_offset"] == nil {
		t.Fatalf("expected both offset rules and the decode rule to match, got %+v", matches)
	}
	if decoded := byRule["base64.decode"]; decoded["decoded"] != "A🙂" || decoded["encoded"] != "__5BAD3YQt4=" {
		t.Fatalf("unexpected decode/encode output: %+v", decoded)
	}
	if matches := rs.EngineCheck(map[string]interface{}{"message": "unrelated"}); len(matches) != 0 {
		t.Fatalf("expected no matches for unrelated data, got %+v", matches)
	}
}

func TestBase64RuleValidation(t *testing.T) {
	for _, tc := range []struct {
		name, call, want string
	}{
		{"missing needle", `base64OffsetContains(payload)`, "Not enough arguments"},
		{"bad charset type", `base64OffsetContains(payload, "marker", "std", 42)`, "Type mismatch"},
		{"excess options", `base64OffsetContains(payload, "marker", "std", "utf8", "extra")`, "Too many arguments"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := `<root name="base64" type="DETECTION"><rule id="r1"><check type="PLUGIN">` + tc.call + `</check></rule></root>`
			if err := Verify("", raw); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Verify: got %v, want %q error", err, tc.want)
			}
		})
	}
}
