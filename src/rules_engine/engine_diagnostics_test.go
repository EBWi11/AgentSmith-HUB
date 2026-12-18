package rules_engine

import (
	"errors"
	"strings"
	"testing"
	"unicode/utf16"

	"AgentSmith-HUB/skill"
)

func TestVerifyDeclarationLocations(t *testing.T) {
	const raw = `<root>
<!-- <rule id="audit"><check/><threshold/></rule> -->
<rule
  id='audit'>
  <check field="ok" type="EQU">x</check>
  <iterator field="items" variable="it" type="ANY">
    <checklist>
      <threshold group_by="it.user" range="2s">3</threshold>
      <check field="it.src" type="WRONG">x</check>
    </checklist>
  </iterator>
  <append field="a">first</append>
  <append field="b" type="PLUGIN">isPrivateIP()</append>
  <checklist condition="t or missing or missing or other"/>
  <threshold id="t" group_by="user" range="bad">3</threshold>
</rule>
<rule id='audit'><check field="ok" type="EQU">x</check></rule>
</root>`
	for range 5 {
		v, err := ValidateWithDetails("", raw)
		if err != nil || v.IsValid || len(v.Errors) != 7 {
			t.Fatalf("diagnostics: %+v %v", v, err)
		}
		for i, want := range []struct {
			line, col int
			node, msg string
		}{
			{8, 7, "threshold", "2s"}, {9, 7, "check", "WRONG"}, {13, 3, "append", "isPrivateIP"},
			{14, 3, "checklist", "missing"}, {14, 3, "checklist", "other"}, {15, 3, "threshold", "bad"}, {17, 1, "rule", "First declared on line 3"},
		} {
			d := v.Errors[i]
			if d.Line != want.line || d.Column != want.col || d.RuleID != "audit" || d.Element != want.node || !strings.Contains(d.Error(), want.msg) {
				t.Errorf("diagnostic %d: %v", i, d)
			}
		}
		if v.Errors[1].Field != "it.src" || !strings.Contains(v.Errors[1].Path, `iterator["items"] / checklist / check`) {
			t.Fatal(v.Errors[1])
		}
	}
	err := Verify("", raw)
	if !errors.Is(err, ErrUnknownConditionReference) || !strings.Contains(err.Error(), "line 17, column 1") {
		t.Fatal(err)
	}
}

func TestVerifyPreciseParserAndCompiler(t *testing.T) {
	const seq = `<sequence group_by="user" within="1m">
    <event id="a"><check field="type" type="EQU">a</check></event>
    <event id="b"><check field="type" type="EQU">b</check></event>
    <condition>a -> unknown</condition>
  </sequence>`
	for _, tc := range []struct {
		body, stage, node, msg string
		line                   int
	}{
		{seq, "compile", "condition", "undefined event 'unknown'", 6},
		{strings.Replace(seq, "1m", "2s", 1), "compile", "sequence", "2s", 3},
		{strings.Replace(seq, `id="b"`, `id="a"`, 1), "parse", "event", "duplicate event", 5},
		{`<checklist condition="ok">
    <check id="ok" type="PLUGIN">cidrMatch(ip, _$net)</check>
  </checklist>`, "parse", "check", "argument 2", 4},
		{`<check type="EQU" field="x">
   foo & bad
  </check>`, "parse", "check", "XML syntax error", 4},
		{`<mask field="x" pattern="["/>`, "parse", "mask", "invalid mask pattern", 3},
		{`<checklist><check type="REGEX" field="x">[</check></checklist>`, "parse", "check", "regex", 3},
		{`<checklist condition="x"/>
  <checklist><check id="x" type="EQU" field="x">x</check></checklist>`, "parse", "checklist", "another <checklist>", 3},
	} {
		raw := "<root>\n<rule id='verify'>\n  " + tc.body + "\n</rule></root>"
		v, err := ValidateWithDetails("", raw)
		if err != nil || len(v.Errors) != 1 {
			t.Fatalf("%s: %+v %v", tc.body, v, err)
		}
		d := v.Errors[0]
		if d.Line != tc.line || d.Column < 1 || d.Stage != tc.stage || d.RuleID != "verify" || d.Element != tc.node || !strings.Contains(strings.ToLower(d.Message), strings.ToLower(tc.msg)) {
			t.Errorf("%s: %v (%s, %s)", tc.body, d, d.Element, d.Stage)
		}
		_, err = NewRuleset("", raw, "example")
		if err == nil || !strings.Contains(err.Error(), d.Error()) {
			t.Errorf("load %v, verify %v", err, d)
		}
	}
}

func TestVerifyColumnsAndWarnings(t *testing.T) {
	const prefix = `<rule id="中文🙂"><append field="x">文本</append>`
	raw := "<root>\r\n" + prefix + `<threshold range="1m" group_by="user" count_field="unused">2</threshold></rule></root>`
	v, err := ValidateWithDetails("", raw)
	if err != nil || !v.IsValid || len(v.Warnings) != 1 {
		t.Fatalf("%+v %v", v, err)
	}
	if w := v.Warnings[0]; w.Line != 2 || w.Column != len(utf16.Encode([]rune(prefix)))+1 || w.RuleID != "中文🙂" || w.Element != "threshold" {
		t.Fatal(w)
	}
}

func TestRulesetSkillExamples(t *testing.T) {
	sk, err := skill.NewSkill("../../config/skill/hub_ruleset_expert.yaml", "", "hub_ruleset_expert")
	if err != nil {
		t.Fatal(err)
	}
	reference, err := sk.Impl().Execute("get_reference", nil)
	if err != nil {
		t.Fatal(err)
	}
	_, examples, ok := strings.Cut(reference, "## 11. Quick Examples")
	if !ok {
		t.Fatal("no examples")
	}
	count := 0
	for _, part := range strings.Split(examples, "<root ")[1:] {
		body, _, closed := strings.Cut(part, "</root>")
		if !closed {
			t.Fatal("incomplete example")
		}
		raw := "<root " + body + "</root>"
		if err := Verify("", raw); err != nil {
			t.Errorf("example %d: %v", count+1, err)
		}
		count++
		if strings.Contains(raw, "privileged_workload") {
			rs, err := NewRulesetForTesting(raw, "demo", "")
			if err != nil {
				t.Fatal(err)
			}
			defer rs.cleanup()
			for i, flag := range []bool{false, true, false} {
				hits := rs.EngineCheck(map[string]any{"containers": []any{map[string]any{"privileged": flag}}, "actor": "a"})
				if len(hits) != []int{0, 1, 1}[i] {
					t.Errorf("event %d: %v", i, hits)
				}
			}
		}
	}
	if count < 7 {
		t.Fatalf("only %d examples", count)
	}
}

func TestVerifyBuiltinCallContracts(t *testing.T) {
	for _, tc := range []struct{ call, reason string }{
		{"isPrivateIP()", "Not enough arguments"},
		{"isPrivateIP(ip,ip)", "Too many arguments"},
		{"cidrMatch(ip,123)", "argument 2"},
		{"replace(input,old)", "Not enough arguments"},
		{"suppress(key)", "Not enough arguments"},
		{"regexExtract(text,pattern)", ""},
		{"suppress(60,user,ip)", ""},
		{"now()", ""},
	} {
		raw := `<root><rule id="plugins"><plugin>` + tc.call + `</plugin></rule></root>`
		err := Verify("", raw)
		if tc.reason == "" && err != nil || tc.reason != "" && (err == nil || !strings.Contains(err.Error(), tc.reason)) {
			t.Errorf("%s: %v", tc.call, err)
		}
	}
}

func TestVerifyOffendingDeclaration(t *testing.T) {
	for _, tc := range []struct {
		name, body, element, detail string
		line                        int
	}{
		{"threshold before check", `<checklist condition="rate">
    <threshold id="rate" group_by="user" range="1m">2</threshold>
    <check id="rate" type="EQU" field="kind">a</check>
  </checklist>`, "check", "first declared on line 3", 4},
		{"check before threshold", `<checklist condition="rate">
    <check id="rate" type="EQU" field="kind">a</check>
    <threshold id="rate" group_by="user" range="1m">2</threshold>
  </checklist>`, "threshold", "first declared on line 3", 4},
		{"missing event key", `<sequence within="1m">
    <event id="a" group_by="user"><check type="EQU" field="kind">a</check></event>
    <event id="b"><check type="EQU" field="kind">b</check></event>
    <condition>a -> b</condition>
  </sequence>`, "event", `event["b"]`, 4},
	} {
		t.Run(tc.name, func(t *testing.T) {
			v, err := ValidateWithDetails("", "<root><rule id=\"r\">\n  "+tc.body+"\n</rule></root>")
			if err != nil || len(v.Errors) != 1 {
				t.Fatalf("%+v, %v", v, err)
			}
			if d := v.Errors[0]; d.Line != tc.line || d.Element != tc.element || !strings.Contains(d.Error(), tc.detail) {
				t.Fatal(d)
			}
		})
	}
}
