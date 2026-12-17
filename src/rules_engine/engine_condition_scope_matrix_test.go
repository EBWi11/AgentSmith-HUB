package rules_engine

// Which elements a condition can name depends on the container the checklist
// lives in.
//
// Only a rule-level <checklist> participates in operand binding, so only there
// can a rule-level check, threshold or iterator be named. A checklist inside an
// iterator or a sequence event is limited to the nodes it declares itself.

import (
	"strings"
	"testing"
)

func TestConditionReferenceScopeMatrix(t *testing.T) {
	const localCheck = `<check id="shared" type="EQU" field="local">true</check>`
	const ruleCheck = `<check id="shared" type="EQU" field="rule">true</check>`
	const ruleThreshold = `<threshold id="shared" group_by="actor" range="60s" local_cache="true">1</threshold>`
	const otherList = `<checklist condition="x"><check id="x" type="EQU" field="x">true</check><threshold id="other_shared" group_by="actor" range="60s" local_cache="true">1</threshold></checklist>`

	cases := []struct {
		name string
		body string
		want string // "" means accepted
	}{
		{
			name: "rule checklist names its own check",
			body: `<checklist condition="shared">` + localCheck + `</checklist>`,
		},
		{
			name: "rule checklist names a rule-level check",
			body: `<checklist condition="shared"><check id="ok" type="EQU" field="ok">true</check></checklist>` + ruleCheck,
		},
		{
			name: "rule checklist names a rule-level threshold",
			body: `<checklist condition="shared"><check id="ok" type="EQU" field="ok">true</check></checklist>` + ruleThreshold,
		},
		{
			name: "rule checklist names an element of another rule checklist",
			body: `<checklist condition="x"><check id="ok" type="EQU" field="ok">true</check></checklist>` + otherList,
			want: "another <checklist>",
		},
		{
			name: "iterator checklist names its own check",
			body: `<iterator type="ANY" field="items" variable="it"><checklist condition="shared">` +
				`<check id="shared" type="EQU" field="it">ok</check></checklist></iterator>`,
		},
		{
			name: "iterator checklist names a rule-level threshold",
			body: ruleThreshold + `<iterator type="ANY" field="items" variable="it"><checklist condition="shared">` +
				`<check id="ok" type="EQU" field="it">ok</check></checklist></iterator>`,
			want: "unknown checklist condition reference",
		},
		{
			name: "iterator checklist names a rule-level check",
			body: ruleCheck + `<iterator type="ANY" field="items" variable="it"><checklist condition="shared">` +
				`<check id="ok" type="EQU" field="it">ok</check></checklist></iterator>`,
			want: "unknown checklist condition reference",
		},
		{
			name: "iterator checklist names another checklist's element",
			body: otherList + `<iterator type="ANY" field="items" variable="it"><checklist condition="other_shared">` +
				`<check id="ok" type="EQU" field="it">ok</check></checklist></iterator>`,
			want: "unknown checklist condition reference",
		},
		{
			name: "sequence event checklist names its own threshold",
			body: `<sequence within="60s" group_by="actor"><event id="e1"><checklist condition="a and rate">` +
				`<check id="a" type="EQU" field="ok">true</check>` +
				`<threshold id="rate" group_by="actor" range="60s" local_cache="true">1</threshold>` +
				`</checklist></event><event id="e2"><check type="EQU" field="ok">true</check></event>` +
				`<condition>e1 -&gt; e2</condition></sequence>`,
		},
		{
			name: "sequence event checklist names a rule-level check",
			body: ruleCheck + `<sequence within="60s" group_by="actor"><event id="e1"><checklist condition="shared">` +
				`<check id="ok" type="EQU" field="ok">true</check></checklist></event>` +
				`<event id="e2"><check type="EQU" field="ok">true</check></event>` +
				`<condition>e1 -&gt; e2</condition></sequence>`,
			want: "unknown checklist condition reference",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := verifyRuleBody(t, tc.body)
			switch {
			case tc.want == "" && err != nil:
				t.Fatalf("expected the rule to be accepted, got %v", err)
			case tc.want != "" && err == nil:
				t.Fatalf("expected an error mentioning %q, got none", tc.want)
			case tc.want != "" && !strings.Contains(err.Error(), tc.want):
				t.Fatalf("expected an error mentioning %q, got %v", tc.want, err)
			}
		})
	}
}

// A checklist inside an iterator may mix its own check with its own threshold;
// the threshold is evaluated per item against the iteration context.
func TestIteratorChecklistWithLocalThreshold(t *testing.T) {
	build := func() *Ruleset {
		return buildThresholdRuleset(t, `<root type="DETECTION"><rule id="r">
		<iterator type="ANY" field="items" variable="it">
			<checklist condition="ok and rate">
				<check id="ok" type="EQU" field="it">ok</check>
				<threshold id="rate" group_by="it" range="60s" local_cache="true">1</threshold>
			</checklist>
		</iterator>
	</rule></root>`)
	}

	// A single item seeds the counter, so the checklist is false for it.
	if got := len(build().EngineCheck(map[string]any{"items": []any{"ok"}})); got != 0 {
		t.Fatalf("the first item seeds the counter, got %d", got)
	}
	// Two identical items: the second one crosses the threshold.
	if got := len(build().EngineCheck(map[string]any{"items": []any{"ok", "ok"}})); got != 1 {
		t.Fatalf("the second matching item should fire, got %d", got)
	}
	// An item that fails the check is rejected before the threshold, so it
	// cannot fire however often it repeats.
	if got := len(build().EngineCheck(map[string]any{"items": []any{"other", "other"}})); got != 0 {
		t.Fatalf("the check must gate the threshold, got %d", got)
	}
}
