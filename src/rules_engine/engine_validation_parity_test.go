package rules_engine

import (
	"strings"
	"testing"
)

func TestValidationAndRuntimeParity(t *testing.T) {
	const check = `<check type="EQU" field="kind">a</check>`
	const sequence = `<sequence within="1m" group_by="user"><event id="a">BODY</event><event id="b"><check type="EQU" field="kind">b</check></event><condition>a -> b</condition></sequence>`
	event := func(body string) string { return strings.Replace(sequence, "BODY", body, 1) }
	mixedKeys := strings.Replace(event(check), `<event id="a">`, `<event id="a" group_by="ip,host">`, 1)
	eventKeys := strings.Replace(mixedKeys, `group_by="user"`, "", 1)
	for _, tc := range []struct {
		name, body string
		valid      bool
	}{
		{"delimiter missing from value", `<check type="EQU" field="kind" logic="OR" delimiter="|">a</check>`, false},
		{"short nested window", `<iterator type="ANY" field="items" variable="x"><checklist><threshold group_by="x.user" range="1s">2</threshold></checklist></iterator>`, false},
		{"sequence key has priority", mixedKeys, true},
		{"missing event key", eventKeys, false},
		{"unequal event keys", strings.Replace(eventKeys, `<event id="b">`, `<event id="b" group_by="ip">`, 1), false},
		{"unknown event", strings.Replace(event(check), "a -> b", "a -> c", 1), false},
		{"invalid event check", event(`<check type="EQU">a</check>`), false},
		{"duplicate event operands", event(`<checklist condition="a"><check id="a" type="EQU" field="kind">a</check><threshold id="a" group_by="user" range="1m">2</threshold></checklist>`), false},
		{"ignored event child", event(check + `<iterator type="ANY" field="items" variable="x">` + check + `</iterator>`), false},
		{"ignored sequence child", strings.Replace(event(check), "<condition>", check+"<condition>", 1), false},
		{"two conditions", strings.Replace(event(check), "</sequence>", "<condition>b -> a</condition></sequence>", 1), false},
		{"nested rule", `<rule id="inner">` + check + `</rule>`, false},
		{"nested check", `<check type="EQU" field="user">` + check + `</check>`, false},
		{"nested leaf", `<append field="a">` + check + `</append>`, false},
		{"unterminated plugin argument", event(`<checklist><check type="PLUGIN">isPrivateIP(")</check></checklist>`), false},
		{"empty regex", `<check type="REGEX" field="user"/>`, false},
		{"event checklist", event(`<checklist condition="ok"><check id="ok" type="EQU" field="kind">a</check></checklist>`), true},
		{"nested local threshold", `<iterator type="ALL" field="items" variable="x"><checklist condition="rate"><threshold id="rate" group_by="x.user" range="1m">2</threshold></checklist></iterator>`, true},
		{"legacy lifted iterator", `<checklist condition="flag or elevated"><check id="flag" type="EQU" field="kind">a</check><iterator type="ANY" field="items" variable="x"><check id="elevated" type="EQU" field="x.privileged">true</check></iterator></checklist>`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := "<root type=\"DETECTION\">\n<rule id=\"test\">\n" + tc.body + "\n</rule></root>"
			v, err := ValidateWithDetails("", raw)
			if err != nil || v.IsValid != tc.valid || (len(v.Errors) == 0) != tc.valid {
				t.Errorf("editor: %+v, %v", v, err)
			}
			if err := Verify("", raw); (err == nil) != tc.valid {
				t.Errorf("verify: %v", err)
			}
			for name, load := range map[string]func() (*Ruleset, error){
				"load": func() (*Ruleset, error) { return NewRuleset("", raw, "probe") },
				"test": func() (*Ruleset, error) { return NewRulesetForTesting(raw, "probe", "") },
				"restart": func() (*Ruleset, error) {
					return NewFromExisting(&Ruleset{RawConfig: raw, RulesetID: "probe"}, "INPUT.in.RULESET.probe")
				},
			} {
				rs, err := load()
				if rs != nil {
					rs.cleanup()
				}
				if (err == nil) != tc.valid {
					t.Errorf("%s: %v", name, err)
				}
			}
		})
	}
}

func TestSequenceNestedThresholdCountsOnce(t *testing.T) {
	for _, cond := range []string{"", ` condition="rate"`} {
		for _, group := range []string{`group_by="user"`, ""} {
			perEvent := ""
			if group == "" {
				perEvent = `group_by="user"`
			}
			raw := `<root type="DETECTION"><rule id="test"><sequence within="1m" ` + group + `>
				<event id="a" ` + perEvent + `><check type="EQU" field="kind">a</check></event>
				<event id="b" ` + perEvent + `><check type="EQU" field="kind">b</check>
				    <checklist` + cond + `><threshold id="rate" group_by="user" range="1m" local_cache="true">1</threshold></checklist>
				</event><condition>a -> b</condition>
			</sequence></rule></root>`
			rs, err := NewRulesetForTesting(raw, "seq", "")
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(rs.cleanup)
			for i, kind := range []string{"a", "b", "b"} {
				// Checking a draft between events must preserve both the active
				// sequence and its nested threshold counter.
				if i > 0 {
					verifyEngineFixture(t, raw)
					if err := Verify("", strings.Replace(raw, "a -> b", "a -> missing", 1)); err == nil {
						t.Fatal("Verify accepted an undefined event")
					}
				}
				got := len(rs.EngineCheck(map[string]any{"user": "alice", "kind": kind}))
				if got != []int{0, 0, 1}[i] {
					t.Errorf("group=%q cond=%q step %d: hits=%d", group, cond, i, got)
				}
			}
		}
	}
}

func TestNestedPluginContracts(t *testing.T) {
	for _, shape := range []string{
		"%s", "<checklist>%s</checklist>",
		`<iterator type="ANY" variable="it" field="items">%s</iterator>`,
		`<iterator type="ANY" variable="it" field="items"><checklist>%s</checklist></iterator>`,
		`<sequence group_by="ip" within="1m"><event id="a"><checklist>%s</checklist></event><event id="b"><check type="NOTNULL" field="ip"/></event><condition>a -> b</condition></sequence>`,
	} {
		for _, tc := range []struct {
			call string
			ok   bool
		}{{"isPrivateIP(ip)", true}, {"base64Encode(ip)", false}} {
			raw := `<root><rule id="plugin">` + strings.Replace(shape, "%s", `<check field="" type="PLUGIN">`+tc.call+`</check>`, 1) + `</rule></root>`
			if err := Verify("", raw); (err == nil) != tc.ok {
				t.Errorf("%s with %s: %v", shape, tc.call, err)
			}
		}
	}
}

func TestXMLTextBoundaries(t *testing.T) {
	raw := `<root><rule id="mixed"><check type="EQU" field="kind">pre<![CDATA[<x>]]><!-- comment -->post</check>
	<append field="result">pre<![CDATA[<x>]]>post</append></rule></root>`
	rs, err := NewRulesetForTesting(raw, "mixed", "")
	if err != nil {
		t.Fatal(err)
	}
	defer rs.cleanup()
	got := rs.EngineCheck(map[string]any{"kind": "pre<x>post"})
	if len(got) != 1 || got[0]["result"] != "pre<x>post" {
		t.Fatalf("split XML text: %+v", got)
	}
	for _, invalid := range []string{"", "<root/><root/>", "<root><check type=\"ISNULL\" field=\"ip\"/></root>", `<root><rule id="r"><threshold group_by="ip" range="1m"><check type="EQU" field="x">2</check></threshold></rule></root>`} {
		if err := Verify("", invalid); err == nil {
			t.Errorf("accepted %q", invalid)
		}
	}
}

func TestCEPPreselectionUnknownThreshold(t *testing.T) {
	for _, tc := range []struct {
		expr string
		want bool
	}{
		{"rate and ok", true}, {"not rate and ok", true}, {"not (rate or ok)", false},
		{"not (rate and ok)", true}, {"rate and not ok", false}, {"not ok or rate", true},
	} {
		c := Checklist{Condition: tc.expr}
		if err := c.compileCondition(); err != nil {
			t.Fatal(err)
		}
		if possibleCondition(c.ConditionAST.ExprAST, map[string]bool{"ok": true}, true) != tc.want {
			t.Error(tc.expr)
		}
	}
}

func TestSequenceIncompleteGroupCannotJoinEvents(t *testing.T) {
	for _, scope := range []string{"sequence", "event"} {
		group := `group_by="tenant,user"`
		seq, ev := group, ""
		if scope == "event" {
			seq, ev = "", group
		}
		raw := `<root><rule id="join"><sequence within="1m" ` + seq + `>
			<event id="a" ` + ev + `><check type="EQU" field="kind">a</check></event>
			<event id="b" ` + ev + `><check type="EQU" field="kind">b</check></event>
			<condition>a -> b</condition></sequence></rule></root>`
		rs, err := NewRulesetForTesting(raw, "group", "")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(rs.cleanup)
		for i, event := range []map[string]any{
			{"kind": "a", "tenant": "same"}, {"kind": "b", "user": "same"},
			{"kind": "a", "tenant": "a", "user": "alice"}, {"kind": "b", "tenant": "b", "user": "alice"},
			{"kind": "b", "tenant": "a", "user": "alice"},
		} {
			if got := len(rs.EngineCheck(event)); got != []int{0, 0, 0, 0, 1}[i] {
				t.Errorf("scope=%s step=%d hits=%d", scope, i, got)
			}
		}
	}
}

func TestPluginArgumentBoundaries(t *testing.T) {
	for _, call := range []string{`f(")`, `f(')`, `f("abc\)`, `f("a""b")`, `f(,ip)`, `f(ip,,port)`, `f(ip, )`, `f(字段)`} {
		t.Run(call, func(t *testing.T) {
			if _, _, err := ParseFunctionCall(call); err == nil {
				t.Errorf("accepted invalid call %q", call)
			}
		})
	}
	if _, args, err := ParseFunctionCall("f( )"); err != nil || len(args) != 0 {
		t.Fatalf("empty call: %v %v", args, err)
	}
	_, args, negated, err := ParseCheckNodePluginCall(`!f("中文,标点", 'it\'s', "", conn.id\.addr)`)
	if err != nil || !negated || len(args) != 4 {
		t.Fatalf("valid arguments: %v %v", args, err)
	}
	for i, want := range []string{"中文,标点", "it's", "", `conn.id\.addr`} {
		if args[i].Value != want {
			t.Errorf("argument %d = %v, want %q", i, args[i].Value, want)
		}
	}
}

func TestGroupByValueBoundaries(t *testing.T) {
	for _, tc := range []struct{ name, body string }{
		{"threshold", `<threshold group_by="tenant,user" range="1m" local_cache="true">1</threshold>`},
		{"sequence", `<sequence group_by="tenant,user" within="1m">
			<event id="a"><check type="EQU" field="kind">a</check></event>
			<event id="b"><check type="EQU" field="kind">b</check></event>
			<condition>a -> b</condition></sequence>`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rs, err := NewRulesetForTesting(`<root><rule id="group">`+tc.body+`</rule></root>`, "group", "")
			if err != nil {
				t.Fatal(err)
			}
			defer rs.cleanup()
			for i, event := range []map[string]any{
				{"kind": "a", "tenant": "a|b", "user": "c"},
				{"kind": "b", "tenant": "a", "user": "b|c"},
				{"kind": "b", "tenant": "a|b", "user": "c"},
			} {
				if got := len(rs.EngineCheck(event)); got != []int{0, 0, 1}[i] {
					t.Errorf("step %d: hits=%d", i, got)
				}
			}
		})
	}
}

func TestSequenceStateScope(t *testing.T) {
	const seq = `<sequence group_by="user" within="1m">
		<event id="a"><check type="EQU" field="kind">a</check></event>
		<event id="b"><check type="EQU" field="kind">b</check></event>
		<condition>a -> b</condition></sequence>`
	rs, err := NewRulesetForTesting(`<root><rule id="r">`+seq+`</rule><rule id="r1">`+seq+`</rule><rule id="other">`+seq+`</rule><rule id="multi">`+seq+seq+`</rule></root>`, "scope", "")
	if err != nil {
		t.Fatal(err)
	}
	defer rs.cleanup()
	keys := map[string]string{}
	for _, rule := range rs.Rules {
		user := "alice|"
		if rule.ID == "r" {
			user = "1alice|"
		}
		for _, s := range rule.SequenceMap {
			key := BuildStateKey(s.GroupByID, user)
			if seen, ok := keys[key]; ok {
				t.Errorf("shared state for %s and %s", seen, rule.ID)
			}
			keys[key] = rule.ID
			if rule.ID == "other" && key != BuildStateKey("scope:other", user) {
				t.Error("unambiguous state must keep the original key")
			}
		}
	}
	// Editing an unrelated preceding rule must not change either sequence's key.
	alone, err := NewRulesetForTesting(`<root><rule id="multi">`+seq+seq+`</rule></root>`, "scope", "")
	if err != nil {
		t.Fatal(err)
	}
	defer alone.cleanup()
	for _, s := range alone.Rules[0].SequenceMap {
		if keys[BuildStateKey(s.GroupByID, "alice|")] != "multi" {
			t.Error("unrelated rules changed the sequence key")
		}
	}
	for _, event := range []map[string]any{{"kind": "a", "user": "1alice"}, {"kind": "b", "user": "alice"}} {
		if got := rs.EngineCheck(event); len(got) != 0 {
			t.Errorf("cross-rule match: %v", got)
		}
	}
}
