package rules_engine

import (
	"errors"
	"strings"
	"testing"
	"time"
)

// Exercise the editor's save path on the same fixtures the low-level engine
// tests execute. Keep verification out of benchmark setup and timed loops.
func verifyEngineFixture(tb testing.TB, raw string) {
	tb.Helper()
	if _, bench := tb.(*testing.B); bench {
		return
	}
	if err := Verify("", raw); err != nil {
		tb.Fatalf("Verify rejected engine fixture: %v", err)
	}
}

// Test the public load path independently of the low-level fixture builders.
// Verify can report multiple errors, while startup returns just the first.
func verifyAndLoad(t *testing.T, raw string) (*Ruleset, error) {
	t.Helper()
	err := Verify("", raw)
	rs, loadErr := NewRulesetForTesting(raw, "verify", "")
	if rs != nil {
		t.Cleanup(rs.cleanup)
	}
	if (err == nil) != (loadErr == nil) {
		t.Fatalf("Verify: %v, load: %v", err, loadErr)
	}
	if err != nil {
		var first ValidationError
		if !errors.As(err, &first) || !strings.Contains(loadErr.Error(), first.Error()) ||
			errors.Is(first, ErrUnknownConditionReference) != errors.Is(loadErr, ErrUnknownConditionReference) {
			t.Fatalf("inconsistent diagnostics: Verify: %v, load: %v", err, loadErr)
		}
	}
	return rs, err
}

// The same check can be evaluated directly, bound to a condition, or evaluated
// inside an iterator or a CEP event. Preserve its declaration for diagnostics.
func TestVerifyCheckAcrossScopes(t *testing.T) {
	const list = `<checklist condition="hit">CHECK</checklist>`
	const iter = `<iterator type="ANY" field="items" variable="obj">CHECK</iterator>`
	const seq = `<sequence within="1m" group_by="user">
  <event id="start"><check type="EQU" field="kind">seed</check></event>
  <event id="finish"><check type="EQU" field="kind">candidate</check>CHECK</event>
  <condition>start -> finish</condition>
</sequence>`
	for _, scope := range []struct {
		name, body string
	}{
		{"rule", "CHECK"},
		{"condition", list},
		{"forward reference", `<checklist condition="hit"/>CHECK`},
		{"iterator", iter},
		{"iterator condition", strings.Replace(iter, "CHECK", list, 1)},
		{"lifted iterator", strings.Replace(list, "CHECK", iter, 1)},
		{"event", seq},
		{"event condition", strings.Replace(seq, "CHECK", list, 1)},
	} {
		t.Run(scope.name, func(t *testing.T) {
			before, after, _ := strings.Cut(scope.body, "CHECK")
			prefix := "<root type=\"DETECTION\">\n<rule id=\"audit\">\n" + before + "\n  "
			xml := func(check string) string {
				return prefix + `<check id="hit" ` + check + "</check>\n" + after + "\n</rule></root>"
			}
			for _, tc := range []struct {
				name, check string
				miss, hit   any
			}{
				{"boolean", `type="EQU" field="obj.value">true`, false, true},
				{"numeric boundary", `type="MT" field="obj.value">10`, 10, 11},
				{"delimiter", `type="EQU" field="obj.value" logic="OR" delimiter="|">a|b`, "ab", "b"},
				{"CDATA", `type="REGEX" field="obj.value"><![CDATA[^a<&b$]]>`, "a&b", "a<&b"},
				{"dynamic regex", `type="REGEX" field="obj.value">_$obj.pattern`, "ab", "abc"},
				{"boolean plugin", `type="PLUGIN">isPrivateIP(obj.value)`, "8.8.8.8", "10.0.0.1"},
			} {
				t.Run(tc.name, func(t *testing.T) {
					rs, err := verifyAndLoad(t, xml(tc.check))
					if err != nil {
						t.Fatal(err)
					}
					if strings.Contains(scope.body, "<sequence") {
						if hits := rs.EngineCheck(map[string]any{"user": "u", "kind": "seed"}); len(hits) != 0 {
							t.Fatal("sequence matched its first event alone")
						}
					}
					for want, value := range []any{tc.miss, tc.hit} {
						event := map[string]any{"user": "u", "kind": "candidate"}
						obj := map[string]any{"value": value, "pattern": "^abc$"}
						if strings.Contains(scope.body, "<iterator") {
							event["items"] = []any{map[string]any{"value": tc.miss, "pattern": "^other$"}, obj}
						} else {
							event["obj"] = obj
						}
						if got := len(rs.EngineCheck(event)); got != want {
							t.Fatalf("value %v: got %d hits, want %d", value, got, want)
						}
					}
				})
			}
			for _, tc := range []struct{ name, check, reason string }{
				{"unknown type", `type="NOPE" field="obj.value">x`, "NOPE"},
				{"missing field", `type="EQU">x`, "field"},
				{"invalid delimiter", `type="EQU" field="obj.value" logic="OR" delimiter="|">x`, "delimiter"},
				{"bad regex", `type="REGEX" field="obj.value">[`, "regex"},
				{"non boolean", `type="PLUGIN">base64Encode(obj.value)`, "bool"},
				{"missing argument", `type="PLUGIN">cidrMatch(obj.value)`, "not enough arguments"},
				{"wrong argument type", `type="PLUGIN">cidrMatch(obj.value,123)`, "argument 2"},
				{"unknown plugin", `type="PLUGIN">missingPlugin(obj.value)`, "missingPlugin"},
			} {
				t.Run(tc.name, func(t *testing.T) {
					_, err := verifyAndLoad(t, xml(tc.check))
					var d ValidationError
					if !errors.As(err, &d) || d.RuleID != "audit" || d.Element != "check" ||
						d.Line != 1+strings.Count(prefix, "\n") || d.Column != 3 ||
						!strings.Contains(strings.ToLower(d.Message+" "+d.Detail), strings.ToLower(tc.reason)) {
						t.Fatalf("expected %q at check declaration, got %v", tc.reason, err)
					}
				})
			}
		})
	}
}

func TestVerifyTimePluginLiterals(t *testing.T) {
	for _, tc := range []struct {
		call string
		want any
	}{
		{"dayOfWeek(0)", int(time.Unix(0, 0).Weekday())},
		{"hourOfDay(0.0)", time.Unix(0, 0).Hour()},
		{"hourOfDay(0.5)", nil},
		{"dayOfWeek(true)", nil},
		{"tsToDate(9223372036854775808)", nil},
		{"tsToDate(0)", "1970-01-01T00:00:00Z"},
		{"tsToDate(-1)", "1969-12-31T23:59:59Z"},
		{`tsToDate("0")`, nil},
		{"tsToDate(0.5)", nil},
		{`parseTimestamp("1970", "2006", 1.5)`, nil},
		{`parseTimestamp("1970", "2006", 1.0)`, int64(1)},
	} {
		t.Run(tc.call, func(t *testing.T) {
			raw := `<root type="DETECTION"><rule id="time"><append type="PLUGIN" field="out">` + tc.call + `</append></rule></root>`
			rs, err := verifyAndLoad(t, raw)
			if tc.want == nil {
				if err == nil || !strings.Contains(err.Error(), "Type mismatch") {
					t.Fatalf("expected a type mismatch, got %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			hits := rs.EngineCheck(map[string]any{"key": "value"})
			if len(hits) != 1 || hits[0]["out"] != tc.want {
				t.Fatalf("expected %v, got %v", tc.want, hits)
			}
		})
	}
}
