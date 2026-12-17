package rules_engine

// Composite rules: several syntax features stacked in one rule.
//
// The unit tests elsewhere exercise one feature at a time. These build the kind
// of rule an author actually writes — a guard, a condition over a check and an
// iterator, a counter, and data writes — and check the rule as a whole, for both
// DETECTION and EXCLUDE roots.

import (
	"slices"
	"testing"
)

// The full stack: guard checks, a condition mixing a check with a bound
// iterator, an inline threshold, and every write operation.
const compositeDetectionRule = `<root type="DETECTION"><rule id="escape">
	<check type="EQU" field="verb">create</check>
	<check type="EQU" field="resource">pods</check>
	<checklist condition="pod_privileged or container_privileged">
		<check id="pod_privileged" type="EQU" field="pod.privileged">true</check>
		<iterator type="ANY" field="containers" variable="c">
			<check id="container_privileged" type="EQU" field="c.privileged">true</check>
		</iterator>
	</checklist>
	<append field="verdict">escape</append>
	<modify field="severity">high</modify>
	<mask field="secret"/>
	<del>scratch</del>
</rule></root>`

func TestCompositeRuleStacksEveryFeature(t *testing.T) {
	rs := buildRulesetFromXML(t, compositeDetectionRule)

	base := func() map[string]any {
		return map[string]any{
			"verb":       "create",
			"resource":   "pods",
			"pod":        map[string]any{"privileged": false},
			"containers": []any{map[string]any{"privileged": false}},
			"secret":     "s3cr3t",
			"scratch":    "remove me",
		}
	}

	t.Run("second container decides", func(t *testing.T) {
		data := base()
		data["containers"] = []any{
			map[string]any{"privileged": false},
			map[string]any{"privileged": true},
		}
		out := rs.EngineCheck(data)
		if len(out) != 1 {
			t.Fatalf("expected a hit, got %d", len(out))
		}
		got := out[0]
		if got["verdict"] != "escape" || got["severity"] != "high" {
			t.Errorf("writes missing: verdict=%v severity=%v", got["verdict"], got["severity"])
		}
		if got["secret"] != defaultMaskReplacement {
			t.Errorf("mask did not run: secret=%v", got["secret"])
		}
		if _, exists := got["scratch"]; exists {
			t.Error("del did not run")
		}
		if got[HitRuleIdFieldName] != "TEST.RS.escape" {
			t.Errorf("hit rule id = %v", got[HitRuleIdFieldName])
		}
		// Every field the rule reads must be reported, including the ones owned
		// by the bound iterator.
		for _, field := range []string{"verb", "resource", "pod.privileged", "containers", "c.privileged"} {
			if !slices.Contains(rs.Rules[0].HitFields, field) {
				t.Errorf("hit fields %v lost %q", rs.Rules[0].HitFields, field)
			}
		}
	})

	t.Run("pod level alone decides", func(t *testing.T) {
		data := base()
		data["pod"] = map[string]any{"privileged": true}
		if got := len(rs.EngineCheck(data)); got != 1 {
			t.Fatalf("expected a hit, got %d", got)
		}
	})

	t.Run("no privilege anywhere", func(t *testing.T) {
		data := base()
		data["containers"] = []any{map[string]any{"privileged": false}, map[string]any{"privileged": false}}
		if got := len(rs.EngineCheck(data)); got != 0 {
			t.Fatalf("expected no hit, got %d", got)
		}
	})

	t.Run("earlier guard blocks", func(t *testing.T) {
		data := base()
		data["verb"] = "delete"
		data["containers"] = []any{map[string]any{"privileged": true}}
		if got := len(rs.EngineCheck(data)); got != 0 {
			t.Fatalf("expected no hit, got %d", got)
		}
	})

	t.Run("missing array", func(t *testing.T) {
		data := base()
		delete(data, "containers")
		if got := len(rs.EngineCheck(data)); got != 0 {
			t.Fatalf("expected no hit, got %d", got)
		}
	})
}

// An inline threshold inside an iterator counts per item value against the
// iteration context, so a fresh group seeds on first sight and only fires when
// the same value repeats.
func TestThresholdInsideIteratorCountsPerItem(t *testing.T) {
	rs := buildThresholdRuleset(t, `<root type="DETECTION"><rule id="r">
		<iterator type="ANY" field="items" variable="it">
			<check type="NOTNULL" field="it.name"/>
			<threshold group_by="it.name" range="60s" local_cache="true">1</threshold>
		</iterator>
	</rule></root>`)

	// One item: the counter seeds and reports false, so ANY finds nothing.
	if got := len(rs.EngineCheck(map[string]any{"items": []any{map[string]any{"name": "a"}}})); got != 0 {
		t.Fatalf("first sight of a group must not fire, got %d", got)
	}
	// Two items with the same name: the second one exceeds the threshold.
	if got := len(rs.EngineCheck(map[string]any{"items": []any{
		map[string]any{"name": "b"}, map[string]any{"name": "b"},
	}})); got != 1 {
		t.Fatalf("the repeated group must fire, got %d", got)
	}
	// Distinct names never repeat within the array.
	if got := len(rs.EngineCheck(map[string]any{"items": []any{
		map[string]any{"name": "c"}, map[string]any{"name": "d"},
	}})); got != 0 {
		t.Fatalf("distinct groups must not fire, got %d", got)
	}
}

// A checklist inside an iterator is an OR/NOT group evaluated per item.
func TestChecklistInsideIteratorPerItem(t *testing.T) {
	rs := buildRulesetFromXML(t, `<root type="DETECTION"><rule id="r">
		<iterator type="ALL" field="processes" variable="p">
			<check type="NOTNULL" field="p.name"/>
			<checklist condition="encoded and not allowlisted">
				<check id="encoded" type="INCL" field="p.cmd">-EncodedCommand</check>
				<check id="allowlisted" type="INCL" field="p.name">svchost</check>
			</checklist>
		</iterator>
	</rule></root>`)

	cases := []struct {
		name  string
		procs []any
		want  int
	}{
		{"every process encoded", []any{
			map[string]any{"name": "powershell", "cmd": "pwsh -EncodedCommand AAAA"},
			map[string]any{"name": "pwsh", "cmd": "pwsh -EncodedCommand BBBB"},
		}, 1},
		{"one process clean", []any{
			map[string]any{"name": "powershell", "cmd": "pwsh -EncodedCommand AAAA"},
			map[string]any{"name": "cmd", "cmd": "cmd /c dir"},
		}, 0},
		{"encoded but allowlisted", []any{
			map[string]any{"name": "svchost", "cmd": "svchost -EncodedCommand AAAA"},
		}, 0},
		{"empty list", []any{}, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := len(rs.EngineCheck(map[string]any{"processes": tc.procs})); got != tc.want {
				t.Fatalf("hits = %d, want %d", got, tc.want)
			}
		})
	}
}

// Two checklists, one rule-level iterator and one shared threshold in a single
// rule. The rule's operations are AND-ed, so both checklists must hold, and a
// checklist that fails first prevents the later counter from seeing the event.
func TestTwoChecklistsShareOneRule(t *testing.T) {
	rs := buildThresholdRuleset(t, `<root type="DETECTION"><rule id="r">
		<iterator type="ANY" field="items" variable="it">
			<check id="risky_item" type="EQU" field="it.risk">high</check>
		</iterator>
		<threshold id="burst" group_by="actor" range="60s" local_cache="true">1</threshold>
		<checklist condition="risky_item or high_risk">
			<check id="high_risk" type="EQU" field="risk">high</check>
		</checklist>
		<checklist condition="burst and second">
			<check id="second" type="EQU" field="stage">2</check>
		</checklist>
	</rule></root>`)

	event := func(actor, risk, stage string, itemRisk string) map[string]any {
		return map[string]any{
			"actor": actor, "risk": risk, "stage": stage,
			"items": []any{map[string]any{"risk": itemRisk}},
		}
	}

	t.Run("both checklists must hold", func(t *testing.T) {
		// actor b: the first event seeds the counter, the second one fires it.
		if got := len(rs.EngineCheck(event("b", "high", "2", "low"))); got != 0 {
			t.Fatalf("a fresh counter must not fire, got %d", got)
		}
		if got := len(rs.EngineCheck(event("b", "high", "2", "low"))); got != 1 {
			t.Fatalf("the shared counter should fire, got %d", got)
		}
		// The counter resets after firing, so the third event cannot match.
		if got := len(rs.EngineCheck(event("b", "high", "2", "low"))); got != 0 {
			t.Fatalf("the counter must reset after firing, got %d", got)
		}
	})

	t.Run("the iterator operand alone satisfies the first condition", func(t *testing.T) {
		if got := len(rs.EngineCheck(event("i1", "low", "2", "high"))); got != 0 {
			t.Fatalf("fresh counter, got %d", got)
		}
		if got := len(rs.EngineCheck(event("i1", "low", "2", "high"))); got != 1 {
			t.Fatalf("expected a hit from the iterator operand, got %d", got)
		}
	})

	t.Run("a failing first checklist stops the counter", func(t *testing.T) {
		// Three events rejected by the first checklist, then one that survives.
		// Only the surviving event may increment the counter.
		for i := 0; i < 3; i++ {
			if got := len(rs.EngineCheck(event("c", "low", "2", "low"))); got != 0 {
				t.Fatalf("event %d must be rejected early, got %d", i+1, got)
			}
		}
		if got := len(rs.EngineCheck(event("c", "high", "2", "low"))); got != 0 {
			t.Fatalf("the counter must hold one event, not four, got %d", got)
		}
		// The next surviving event is the second one for this actor.
		if got := len(rs.EngineCheck(event("c", "high", "2", "low"))); got != 1 {
			t.Fatalf("expected a hit on the second surviving event, got %d", got)
		}
	})
}

// The same stacked rule under an EXCLUDE root drops matching events and passes
// the rest through with its writes applied.
func TestCompositeRuleUnderExclude(t *testing.T) {
	rs := buildRulesetFromXML(t, `<root type="EXCLUDE"><rule id="drop">
		<checklist condition="noisy or internal">
			<check id="noisy" type="EQU" field="channel">health</check>
			<iterator type="ANY" field="hosts" variable="h">
				<check id="internal" type="START" field="h">10.</check>
			</iterator>
		</checklist>
		<mask field="token"/>
	</rule></root>`)

	dropped := []map[string]any{
		{"channel": "health", "token": "t", "hosts": []any{"10.1.1.1"}},
		{"channel": "app", "token": "t", "hosts": []any{"10.1.1.1"}},
	}
	for i, data := range dropped {
		if out := rs.EngineCheck(data); len(out) != 0 {
			t.Fatalf("event %d should be excluded, got %d results", i+1, len(out))
		}
	}

	passed := map[string]any{"channel": "app", "token": "t", "hosts": []any{"172.16.0.1"}}
	out := rs.EngineCheck(passed)
	if len(out) != 1 {
		t.Fatalf("expected the event to pass through, got %d", len(out))
	}
	if out[0]["token"] != defaultMaskReplacement {
		t.Fatalf("the mask must still apply on the pass-through path: token=%v", out[0]["token"])
	}
}

// Composite rules in one ruleset stay independent: each emits its own result in
// document order, and a failing rule does not disturb the others.
func TestSeveralCompositeRulesStayIndependent(t *testing.T) {
	rs := buildRulesetFromXML(t, `<root type="DETECTION">
		<rule id="first">
			<check type="EQU" field="kind">a</check>
			<checklist condition="x or y">
				<check id="x" type="EQU" field="x">1</check>
				<iterator type="ANY" field="list" variable="i"><check id="y" type="EQU" field="i">1</check></iterator>
			</checklist>
			<append field="tag">first</append>
		</rule>
		<rule id="second">
			<check type="EQU" field="kind">a</check>
			<check type="EQU" field="blocker">yes</check>
		</rule>
		<rule id="third">
			<checklist condition="not blocked">
				<check id="blocked" type="EQU" field="blocker">yes</check>
			</checklist>
			<append field="tag">third</append>
		</rule>
	</root>`)

	out := rs.EngineCheck(map[string]any{
		"kind": "a", "x": "0", "list": []any{"0", "1"}, "blocker": "no",
	})
	if len(out) != 2 {
		t.Fatalf("expected two hits, got %d", len(out))
	}
	if out[0][HitRuleIdFieldName] != "TEST.RS.first" || out[0]["tag"] != "first" {
		t.Errorf("first rule result = %v", out[0])
	}
	if out[1][HitRuleIdFieldName] != "TEST.RS.third" || out[1]["tag"] != "third" {
		t.Errorf("third rule result = %v", out[1])
	}
	if _, exists := out[0][HitFieldsFieldName]; !exists {
		t.Error("hit fields should be reported")
	}
}
