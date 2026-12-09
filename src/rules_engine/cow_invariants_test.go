package rules_engine

// Invariants for the copy-on-write write path.
//
// The engine hands the caller's event to every rule. A rule that writes works
// on a copy, and that copy only owns the part it actually changes. The
// invariants below are what makes that safe:
//
//   - I1 the caller's event is never mutated, whatever the rule does;
//   - I2 replaying the same event yields the same output and does not disturb
//     results that were already handed out;
//   - I3 every result owns its own top level, so rule bookkeeping never leaks;
//   - I4 a plugin can never reach engine state through an argument;
//   - I5 repeated concurrent runs over one shared event are race-free.

import (
	"encoding/json"
	"reflect"
	"sync"
	"testing"

	"AgentSmith-HUB/local_plugin"
	"AgentSmith-HUB/plugin"
)

func canonicalJSON(tb testing.TB, v interface{}) string {
	tb.Helper()
	encoded, err := json.Marshal(v)
	if err != nil {
		tb.Fatalf("marshal %#v: %v", v, err)
	}
	return string(encoded)
}

func mustDeepCopy(tb testing.TB, m map[string]interface{}) map[string]interface{} {
	tb.Helper()
	encoded, err := json.Marshal(m)
	if err != nil {
		tb.Fatalf("marshal input: %v", err)
	}
	var cloned map[string]interface{}
	if err := json.Unmarshal(encoded, &cloned); err != nil {
		tb.Fatalf("unmarshal input: %v", err)
	}
	return cloned
}

// cowEventShapes covers the shapes a real event takes: flat, nested objects,
// arrays of objects and a mix.
func cowEventShapes() map[string]map[string]interface{} {
	return map[string]map[string]interface{}{
		"flat": {
			"action": "LOGIN", "path": "/admin", "src": "10.0.0.1",
		},
		"nested": {
			"action": "LOGIN",
			"request": map[string]interface{}{
				"headers": map[string]interface{}{"authorization": "secret", "type": "text"},
				"body":    map[string]interface{}{"user": map[string]interface{}{"name": "alice", "role": "admin"}},
			},
			"outcome": "FAILURE",
		},
		"arrays": {
			"action": "LOGIN",
			"tags":   []interface{}{"audit", "critical"},
			"items": []interface{}{
				map[string]interface{}{"v": 2, "n": "a"},
				map[string]interface{}{"v": 7, "n": "b"},
			},
			"outcome": "FAILURE",
		},
	}
}

func cowRulesetXML() string {
	return `<root type="DETECTION">
  <rule id="writes">
    <check type="EQU" field="action">LOGIN</check>
    <append field="verdict">hit</append>
    <modify field="outcome">BLOCKED</modify>
    <mask field="request.headers.authorization"/>
    <del>request.body.user.role</del>
  </rule>
  <rule id="reads">
    <check type="EQU" field="action">LOGIN</check>
    <mask field="request.headers.authorization"/>
  </rule>
</root>`
}

// I1: no rule may mutate any part of the caller's event.
func TestCowInvariantInputIsNeverMutated(t *testing.T) {
	rs := buildRulesetFromXML(t, cowRulesetXML())
	for name, shape := range cowEventShapes() {
		input := mustDeepCopy(t, shape)
		before := canonicalJSON(t, input)
		_ = rs.EngineCheck(input)
		if after := canonicalJSON(t, input); after != before {
			t.Fatalf("%s: input mutated\nbefore: %s\nafter:  %s", name, before, after)
		}
	}
}

// I2: a replay over the same event must produce the same output, and must not
// disturb results the caller already holds.
func TestCowInvariantReplayIsStable(t *testing.T) {
	rs := buildRulesetFromXML(t, cowRulesetXML())
	for name, shape := range cowEventShapes() {
		input := mustDeepCopy(t, shape)
		first := rs.EngineCheck(input)
		firstSnapshot := make([]string, len(first))
		for i, out := range first {
			firstSnapshot[i] = canonicalJSON(t, out)
		}

		second := rs.EngineCheck(input)
		if len(second) != len(first) {
			t.Fatalf("%s: replay produced %d results, want %d", name, len(second), len(first))
		}
		for i := range second {
			if got, want := canonicalJSON(t, second[i]), firstSnapshot[i]; got != want {
				t.Fatalf("%s: replay result %d = %s, want %s", name, i, got, want)
			}
			// The first result must be untouched by the second run.
			if got := canonicalJSON(t, first[i]); got != firstSnapshot[i] {
				t.Fatalf("%s: replay mutated earlier result %d\nbefore: %s\nafter:  %s",
					name, i, firstSnapshot[i], got)
			}
		}
	}
}

// I3: results own their top level. Rule bookkeeping on one result must not be
// visible in another, and the input must stay free of it.
func TestCowInvariantResultsOwnTheirTopLevel(t *testing.T) {
	rs := buildRulesetFromXML(t, `<root type="DETECTION">
  <rule id="a"><check type="EQU" field="flag">on</check><append field="verdict">a</append></rule>
  <rule id="b"><check type="EQU" field="flag">on</check><append field="verdict">b</append></rule>
  <rule id="c"><check type="EQU" field="flag">on</check></rule>
</root>`)

	input := map[string]interface{}{"flag": "on", "nested": map[string]interface{}{"k": "v"}}
	got := rs.EngineCheck(input)
	if len(got) != 3 {
		t.Fatalf("expected three hits, got %d", len(got))
	}
	if got[0]["verdict"] != "a" || got[1]["verdict"] != "b" {
		t.Fatalf("results leaked into each other: %#v", got)
	}
	if _, present := input["verdict"]; present {
		t.Fatalf("rule bookkeeping leaked into the input: %#v", input)
	}
	for i, out := range got {
		if _, present := out["verdict"]; present && i == 2 {
			t.Fatalf("result %d must not inherit another rule's append: %#v", i, out)
		}
	}

	// Writing the top level of one result never reaches another.
	got[0]["extra"] = "x"
	for i := 1; i < len(got); i++ {
		if _, present := got[i]["extra"]; present {
			t.Fatalf("result %d shares its top level with result 0: %#v", i, got[i])
		}
	}
	if _, present := input["extra"]; present {
		t.Fatalf("result shares its top level with the input: %#v", input)
	}
}

// I4: a plugin that writes into its argument must not reach the event.
func TestCowInvariantPluginArgumentsAreOwned(t *testing.T) {
	const name = "cowProbeMutator"
	local_plugin.LocalPluginInterfaceAndBoolRes[name] = func(args ...interface{}) (interface{}, bool, error) {
		if len(args) > 0 {
			if m, ok := args[0].(map[string]interface{}); ok {
				m["mutated_by_plugin"] = true
				if inner, ok := m["inner"].(map[string]interface{}); ok {
					inner["mutated_by_plugin"] = true
				}
			}
		}
		return "done", true, nil
	}
	plugin.PluginsMu.Lock()
	plugin.Plugins[name] = &plugin.Plugin{Name: name, Type: plugin.LOCAL_PLUGIN, ReturnType: "interface{}"}
	plugin.PluginsMu.Unlock()
	t.Cleanup(func() {
		delete(local_plugin.LocalPluginInterfaceAndBoolRes, name)
		plugin.PluginsMu.Lock()
		delete(plugin.Plugins, name)
		plugin.PluginsMu.Unlock()
	})

	rs := buildRulesetFromXML(t, `<root type="DETECTION">
  <rule id="r">
    <check type="EQU" field="flag">on</check>
    <append type="PLUGIN" field="plugin_result">cowProbeMutator(payload)</append>
  </rule>
</root>`)

	input := map[string]interface{}{
		"flag":    "on",
		"payload": map[string]interface{}{"inner": map[string]interface{}{"k": "v"}},
	}
	before := canonicalJSON(t, input)
	got := rs.EngineCheck(input)
	if len(got) != 1 || got[0]["plugin_result"] != "done" {
		t.Fatalf("unexpected result: %#v", got)
	}
	if after := canonicalJSON(t, input); after != before {
		t.Fatalf("plugin corrupted the input\nbefore: %s\nafter:  %s", before, after)
	}
}

// I5: one shared event, many goroutines. Under -race this proves the engine
// never writes into the caller's data.
func TestCowInvariantConcurrentSharedInput(t *testing.T) {
	rs := buildRulesetFromXML(t, cowRulesetXML())
	input := mustDeepCopy(t, cowEventShapes()["nested"])
	before := canonicalJSON(t, input)

	var wg sync.WaitGroup
	errs := make(chan string, 8)
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 200; i++ {
				if got := rs.EngineCheck(input); len(got) != 2 {
					errs <- "unexpected hit count"
					return
				}
			}
		}()
	}
	wg.Wait()
	close(errs)
	for msg := range errs {
		t.Fatal(msg)
	}
	if after := canonicalJSON(t, input); after != before {
		t.Fatalf("concurrent runs mutated the input")
	}
}

// A nil event must behave exactly like the previous deep-copy path: writes land
// in an owned empty map instead of panicking.
func TestCowNilEventWrites(t *testing.T) {
	rs := buildRulesetFromXML(t, `<root type="DETECTION">
  <rule id="r"><append field="verdict">hit</append></rule>
</root>`)
	got := rs.EngineCheck(nil)
	if len(got) != 1 {
		t.Fatalf("expected one hit, got %d", len(got))
	}
	if got[0]["verdict"] != "hit" {
		t.Fatalf("append did not land: %#v", got[0])
	}
	if len(got[0]) != 2 { // verdict + hit rule id
		t.Fatalf("unexpected extra fields: %#v", got[0])
	}
}

// A list-style exclude event exercises the pass-through path, where the engine
// may hand the caller's map back out unchanged.
func TestCowExcludePassThroughDoesNotCopyNeedlessly(t *testing.T) {
	rs := buildRulesetFromXML(t, `<root type="EXCLUDE">
  <rule id="drop"><check type="EQU" field="channel">health</check></rule>
</root>`)
	input := map[string]interface{}{"channel": "security", "nested": map[string]interface{}{"k": "v"}}
	got := rs.EngineCheck(input)
	if len(got) != 1 || !reflect.DeepEqual(got[0], input) {
		t.Fatalf("pass-through must return the event unchanged: %#v", got)
	}
}

// The shipped rule corpus exercises every operation type (checks, checklists,
// thresholds, iterators, sequences, plugins, append/modify/mask/del). It is the
// strongest available regression net for the "never mutate the event" rule.
func TestCowInvariantShippedCorpusLeavesInputUntouched(t *testing.T) {
	cases := []struct {
		ruleset string
		events  func(testing.TB) []map[string]interface{}
	}{
		{"rulesets/tps_composite.xml", func(tb testing.TB) []map[string]interface{} {
			return loadEventsFromTestdataJSON(tb, "events/tps_composite_events.json")
		}},
		{"rulesets/full_coverage.xml", func(tb testing.TB) []map[string]interface{} {
			return loadEventsFromTestdataJSON(tb, "events/full_coverage_events.json")
		}},
		{"rulesets/full_coverage_cep.xml", func(tb testing.TB) []map[string]interface{} {
			return loadEventsFromTestdataJSONL(tb, "events/full_coverage_cep_events.jsonl")
		}},
		{"rulesets/full_coverage_exclude.xml", func(tb testing.TB) []map[string]interface{} {
			return loadEventsFromTestdataJSON(tb, "events/full_coverage_exclude_events.json")
		}},
	}

	for _, tc := range cases {
		t.Run(tc.ruleset, func(t *testing.T) {
			rs := loadBuiltRulesetFromTestdata(t, tc.ruleset)
			for i, event := range tc.events(t) {
				input := mustDeepCopy(t, event)
				before := canonicalJSON(t, input)
				_ = rs.EngineCheck(input)
				if after := canonicalJSON(t, input); after != before {
					t.Fatalf("event %d mutated by %s\nbefore: %s\nafter:  %s",
						i, tc.ruleset, before, after)
				}
			}
		})
	}
}
