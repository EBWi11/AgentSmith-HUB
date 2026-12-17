package rules_engine

// Threshold counters under stacking.
//
// Each threshold declaration has independent counters for its group_by
// values. Repeated references to one declaration share its result. Counters
// reset when they fire. Counting also depends on the rule's root
// type, because DETECTION stops at the first failing operation while EXCLUDE
// keeps going.

import (
	"testing"
)

// Multi-field group_by builds a composite key in declaration order, so two
// events differing in one field are different counters.
func TestThresholdGroupByIsolation(t *testing.T) {
	rs := buildThresholdRuleset(t, `<root type="DETECTION"><rule id="r">
		<threshold id="rate" group_by="actor,host" range="60s" local_cache="true">1</threshold>
		<checklist condition="rate"><check id="ok" type="EQU" field="ok">true</check></checklist>
	</rule></root>`)

	event := func(actor, host string) map[string]any {
		return map[string]any{"actor": actor, "host": host, "ok": "true"}
	}
	// Same pair fires on its second event and resets afterwards.
	if got := thresholdHits(rs, 1, event("a", "h1")); got[0] != 0 {
		t.Fatalf("fresh counter fired: %v", got)
	}
	if got := thresholdHits(rs, 2, event("a", "h1")); got[0] != 1 || got[1] != 0 {
		t.Fatalf("second event should fire and reset, got %v", got)
	}
	// A different host is a different counter even for the same actor.
	if got := thresholdHits(rs, 1, event("a", "h2")); got[0] != 0 {
		t.Fatalf("a new group fired immediately: %v", got)
	}
	// A different actor likewise.
	if got := thresholdHits(rs, 1, event("b", "h1")); got[0] != 0 {
		t.Fatalf("a new actor fired immediately: %v", got)
	}
}

// A missing group_by field cannot be counted, so the operand is false and the
// event is not recorded.
func TestThresholdMissingGroupFieldDoesNotCount(t *testing.T) {
	rs := buildThresholdRuleset(t, `<root type="DETECTION"><rule id="r">
		<threshold id="rate" group_by="actor" range="60s" local_cache="true">1</threshold>
		<checklist condition="rate"><check id="ok" type="EQU" field="ok">true</check></checklist>
	</rule></root>`)

	for i := 0; i < 4; i++ {
		if got := len(rs.EngineCheck(map[string]any{"ok": "true"})); got != 0 {
			t.Fatalf("event %d without the group field must not fire, got %d", i+1, got)
		}
	}
	// With the field present the counter starts from zero, proving the earlier
	// events were never recorded.
	if got := thresholdHits(rs, 3, map[string]any{"actor": "a", "ok": "true"}); got[0] != 0 || got[1] != 1 || got[2] != 0 {
		t.Fatalf("counter state leaked from events without a group field: %v", got)
	}
}

// SUM accumulates a numeric field; CLASSIFY counts distinct values.
func TestThresholdSumAndClassifyStackedWithCondition(t *testing.T) {
	t.Run("sum", func(t *testing.T) {
		rs := buildThresholdRuleset(t, `<root type="DETECTION"><rule id="r">
			<checklist condition="ok and rate"><check id="ok" type="EQU" field="ok">true</check></checklist>
			<threshold id="rate" group_by="actor" range="60s" count_type="SUM" count_field="bytes" local_cache="true">100</threshold>
		</rule></root>`)
		var hits []int
		for _, bytes := range []string{"40", "40", "40", "40"} {
			hits = append(hits, len(rs.EngineCheck(map[string]any{"actor": "a", "ok": "true", "bytes": bytes})))
		}
		// 40, 80, 120 > 100 fires and resets, then 40 again.
		if len(hits) != 4 || hits[0] != 0 || hits[1] != 0 || hits[2] != 1 || hits[3] != 0 {
			t.Fatalf("sum hits = %v, want [0 0 1 0]", hits)
		}
	})

	t.Run("classify", func(t *testing.T) {
		rs := buildThresholdRuleset(t, `<root type="DETECTION"><rule id="r">
			<checklist condition="ok and rate"><check id="ok" type="EQU" field="ok">true</check></checklist>
			<threshold id="rate" group_by="actor" range="60s" count_type="CLASSIFY" count_field="target" local_cache="true">2</threshold>
		</rule></root>`)
		var hits []int
		for _, target := range []string{"t1", "t2", "t1", "t3"} {
			hits = append(hits, len(rs.EngineCheck(map[string]any{"actor": "a", "ok": "true", "target": target})))
		}
		// Two distinct values are not enough; the third fires and resets.
		if len(hits) != 4 || hits[0] != 0 || hits[1] != 0 || hits[2] != 0 || hits[3] != 1 {
			t.Fatalf("classify hits = %v, want [0 0 0 1]", hits)
		}
	})
}

// Two thresholds with the same group_by keep separate counters: the key
// includes the declaration, not just the rule and the group values. Because
// they are mandatory sequential steps under DETECTION, the first failing one
// ends the event, so the second only advances on events the first let through.
func TestThresholdCountersAreScopedPerDeclaration(t *testing.T) {
	rs := buildThresholdRuleset(t, `<root type="DETECTION"><rule id="r">
		<check type="EQU" field="ok">true</check>
		<threshold id="a" group_by="actor" range="60s" local_cache="true">1</threshold>
		<threshold id="b" group_by="actor" range="60s" local_cache="true">1</threshold>
	</rule></root>`)

	var hits []int
	for i := 0; i < 4; i++ {
		hits = append(hits, len(rs.EngineCheck(map[string]any{"actor": "x", "ok": "true"})))
	}
	// a fires on even events; b seeds on the event a fires and fires on the
	// next one, so both pass together on event 4.
	if len(hits) != 4 || hits[0] != 0 || hits[1] != 0 || hits[2] != 0 || hits[3] != 1 {
		t.Fatalf("hits = %v, want [0 0 0 1]", hits)
	}
}

// Two thresholds declared in one condition with the same group_by keep separate
// counters. All operands of a condition are evaluated, so both advance on every
// event and cross together; a shared counter would have them seed and fire
// alternately and the rule could never pass.
func TestThresholdCountersPerDeclarationAcrossChecklists(t *testing.T) {
	rs := buildThresholdRuleset(t, `<root type="DETECTION"><rule id="r">
		<checklist condition="one and two">
			<threshold id="one" group_by="actor" range="60s" local_cache="true">1</threshold>
			<threshold id="two" group_by="actor" range="60s" local_cache="true">1</threshold>
		</checklist>
	</rule></root>`)

	if got := thresholdHits(rs, 4, map[string]any{"actor": "x"}); len(got) != 4 ||
		got[0] != 0 || got[1] != 1 || got[2] != 0 || got[3] != 1 {
		t.Fatalf("independent declarations = %v, want [0 1 0 1]", got)
	}
}

// Distinct group_by fields give each threshold its own counter. With no group
// field in common the two rate limits run independently — as long as both are
// evaluated, which a condition guarantees because its operands are all
// evaluated before the expression is applied.
func TestDistinctGroupThresholdsCountIndependently(t *testing.T) {
	rs := buildThresholdRuleset(t, `<root type="DETECTION"><rule id="r">
		<checklist condition="by_actor or by_host">
			<threshold id="by_actor" group_by="actor" range="60s" local_cache="true">1</threshold>
			<threshold id="by_host" group_by="host" range="60s" local_cache="true">1</threshold>
		</checklist>
	</rule></root>`)

	event := map[string]any{"actor": "x", "host": "h"}
	var hits []int
	for i := 0; i < 4; i++ {
		hits = append(hits, len(rs.EngineCheck(event)))
	}
	// Both counters advance on every event, so they fire together.
	if len(hits) != 4 || hits[0] != 0 || hits[1] != 1 || hits[2] != 0 || hits[3] != 1 {
		t.Fatalf("independent counters = %v, want [0 1 0 1]", hits)
	}

	// Mandatory sequential steps behave differently: DETECTION stops at the
	// first failing operation, so the second counter only advances on the
	// events the first one let through.
	sequential := buildThresholdRuleset(t, `<root type="DETECTION"><rule id="r">
		<threshold id="a" group_by="actor" range="60s" local_cache="true">1</threshold>
		<threshold id="b" group_by="host" range="60s" local_cache="true">1</threshold>
	</rule></root>`)
	hits = hits[:0]
	for i := 0; i < 4; i++ {
		hits = append(hits, len(sequential.EngineCheck(event)))
	}
	if len(hits) != 4 || hits[0] != 0 || hits[1] != 0 || hits[2] != 0 || hits[3] != 1 {
		t.Fatalf("sequential counters = %v, want [0 0 0 1] (a seeds, then b catches up)", hits)
	}
}

// A threshold below a failing check only counts events that reach it under
// DETECTION, while EXCLUDE keeps counting behind a failed operation. The same
// event stream therefore crosses the same threshold at a different point.
func TestCounterPositionDependsOnRootType(t *testing.T) {
	const body = `<rule id="r">
		<check type="EQU" field="guard">true</check>
		<checklist condition="ok and rate"><check id="ok" type="EQU" field="ok">true</check></checklist>
		<threshold id="rate" group_by="actor" range="60s" local_cache="true">4</threshold>
	</rule>`
	build := func(root string) *Ruleset {
		return buildThresholdRuleset(t, `<root type="`+root+`">`+body+`</root>`)
	}
	blocked := map[string]any{"actor": "a", "guard": "false", "ok": "true"}
	passing := map[string]any{"actor": "a", "guard": "true", "ok": "true"}

	t.Run("detection stops at the guard", func(t *testing.T) {
		rs := build("DETECTION")
		for i := 0; i < 3; i++ {
			if got := len(rs.EngineCheck(blocked)); got != 0 {
				t.Fatalf("blocked event %d must not match, got %d", i+1, got)
			}
		}
		// Nothing was counted yet, so the fifth passing event crosses 4.
		var hits []int
		for i := 0; i < 5; i++ {
			hits = append(hits, len(rs.EngineCheck(passing)))
		}
		if len(hits) != 5 || hits[0] != 0 || hits[1] != 0 || hits[2] != 0 || hits[3] != 0 || hits[4] != 1 {
			t.Fatalf("detection hits = %v, want [0 0 0 0 1]", hits)
		}
	})

	t.Run("exclude keeps counting", func(t *testing.T) {
		rs := build("EXCLUDE")
		for i := 0; i < 3; i++ {
			// The guard fails, so the rule cannot exclude: the event passes,
			// but the counter still advances.
			if got := len(rs.EngineCheck(blocked)); got != 1 {
				t.Fatalf("blocked event %d must pass through, got %d results", i+1, got)
			}
		}
		// Three events are already counted, so the second passing event
		// crosses the threshold and is dropped.
		if got := len(rs.EngineCheck(passing)); got != 1 {
			t.Fatalf("the fourth event must still pass, got %d results", got)
		}
		if got := len(rs.EngineCheck(passing)); got != 0 {
			t.Fatalf("the fifth event must be excluded, got %d results", got)
		}
	})
}
