package rules_engine

// How threshold operands are counted, on both storage backends.
//
// A rule-level threshold named by a condition is evaluated where the checklist
// that names it runs, so the events it counts depend on that checklist's
// position rather than the threshold's own. That is the documented behaviour and
// it differs from leaving the threshold as a standalone step, so both shapes are
// pinned here.

import (
	"testing"

	"AgentSmith-HUB/common"

	"github.com/alicebob/miniredis/v2"
)

// thresholdHits drives n events through a ruleset and returns the hit count of
// each one.
func thresholdHits(rs *Ruleset, n int, data map[string]any) []int {
	out := make([]int, 0, n)
	for i := 0; i < n; i++ {
		out = append(out, len(rs.EngineCheck(data)))
	}
	return out
}

// A bound threshold counts the event while its checklist runs. A standalone one
// only counts after every earlier step passed, so events rejected earlier never
// reach it.
func TestThresholdOperandCountingPosition(t *testing.T) {
	const actor = "alice"
	const guardFails = 5

	// bound: the checklist holding the threshold runs before the guard.
	bound := buildThresholdRuleset(t, `<root type="DETECTION"><rule id="bound">
		<checklist condition="ok or rate"><check id="ok" type="EQU" field="ok">true</check></checklist>
		<threshold id="rate" group_by="actor" range="60s" local_cache="true">1</threshold>
		<check type="EQU" field="guard">true</check>
	</rule></root>`)

	// A condition cannot count events that never reach its checklist.
	afterGuard := buildThresholdRuleset(t, `<root type="DETECTION"><rule id="after">
		<check type="EQU" field="guard">true</check>
		<checklist condition="ok or rate"><check id="ok" type="EQU" field="ok">true</check></checklist>
		<threshold id="rate" group_by="actor" range="60s" local_cache="true">1</threshold>
	</rule></root>`)

	// mandatory: the same threshold stays a step behind the guard.
	mandatory := buildThresholdRuleset(t, `<root type="DETECTION"><rule id="mandatory">
		<check type="EQU" field="guard">true</check>
		<threshold id="rate" group_by="actor" range="60s" local_cache="true">1</threshold>
	</rule></root>`)

	rejected := map[string]any{"actor": actor, "ok": false, "guard": false}
	accepted := map[string]any{"actor": actor, "ok": false, "guard": true}

	for i := 0; i < guardFails; i++ {
		if hits := bound.EngineCheck(rejected); len(hits) != 0 {
			t.Fatalf("bound: event %d must not match, got %v", i+1, hits)
		}
		afterGuard.EngineCheck(rejected)
		mandatory.EngineCheck(rejected)
	}
	if got := len(bound.EngineCheck(accepted)); got != 1 {
		t.Errorf("bound threshold must count events rejected later, hit = %d", got)
	}
	if got := thresholdHits(afterGuard, 2, accepted); got[0] != 0 || got[1] != 1 {
		t.Errorf("a bound threshold after a guard should count only accepted events: %v", got)
	}
	if got := len(mandatory.EngineCheck(accepted)); got != 0 {
		t.Errorf("a standalone threshold behind a failing guard must not count, hit = %d", got)
	}
}

// A threshold named by two checklists increments once per event, and a failure
// in the second step must not change the count.
func TestSharedThresholdCountsEachEventOnce(t *testing.T) {
	rs := buildThresholdRuleset(t, `<root type="DETECTION"><rule id="shared">
		<threshold id="rate" group_by="actor" range="60s" local_cache="true">1</threshold>
		<checklist condition="rate"><check id="a" type="EQU" field="a">true</check></checklist>
		<checklist condition="rate"><check id="b" type="EQU" field="b">true</check></checklist>
	</rule></root>`)
	rule := &rs.Rules[0]
	if !rule.hasSharedThresholds {
		t.Fatal("threshold must be marked shared")
	}
	// Count > 1 fires and resets, so a double increment would fire on event one.
	if got := thresholdHits(rs, 3, map[string]any{"actor": "x", "a": true, "b": true}); len(got) != 3 || got[0] != 0 || got[1] != 1 || got[2] != 0 {
		t.Fatalf("hits per event = %v, want [0 1 0]", got)
	}
}

// The Redis backend is the default one for thresholds that do not opt into the
// local cache, and it must count exactly like the local one.
func TestThresholdBackendsCountIdentically(t *testing.T) {
	mr := miniredis.RunT(t)
	if err := common.RedisInit(mr.Addr(), ""); err != nil {
		t.Fatalf("start redis: %v", err)
	}

	local := newLocalThresholdCounter()
	t.Cleanup(local.Close)
	localStore := &Ruleset{Cache: local}

	const threshold, window, events = 3, 60, 12
	redisHits := make([]bool, 0, events)
	localHits := make([]bool, 0, events)
	for i := 0; i < events; i++ {
		redisHit, err := RedisFRQSum("TEST:parity:sum", 1, window, threshold)
		if err != nil {
			t.Fatalf("event %d: %v", i+1, err)
		}
		localHit, err := localStore.LocalCacheFRQSum("TEST:parity:sum", 1, window, threshold)
		if err != nil {
			t.Fatalf("event %d: %v", i+1, err)
		}
		redisHits = append(redisHits, redisHit)
		localHits = append(localHits, localHit)
	}
	for i := range redisHits {
		if redisHits[i] != localHits[i] {
			t.Fatalf("event %d: redis=%v local=%v, sequences %v vs %v",
				i+1, redisHits[i], localHits[i], redisHits, localHits)
		}
	}
	if !hasTrue(redisHits) {
		t.Fatal("expected the counter to fire at least once")
	}

	// thresholdSum must route a non-local threshold to Redis.
	ruleset := &Ruleset{}
	fired, err := ruleset.thresholdSum(&Threshold{Value: 1, RangeInt: window}, "TEST:parity:dispatch", 1)
	if err != nil {
		t.Fatal(err)
	}
	if fired {
		t.Fatal("the first event only seeds the counter")
	}
	if fired, err = ruleset.thresholdSum(&Threshold{Value: 1, RangeInt: window}, "TEST:parity:dispatch", 1); err != nil || !fired {
		t.Fatalf("second event must exceed the threshold: fired=%v err=%v", fired, err)
	}
}

// The classify backend must count distinct values the same way on both stores.
func TestClassifyThresholdBackendsCountIdentically(t *testing.T) {
	mr := miniredis.RunT(t)
	if err := common.RedisInit(mr.Addr(), ""); err != nil {
		t.Fatalf("start redis: %v", err)
	}

	local := newLocalThresholdCounter()
	t.Cleanup(local.Close)
	classify := newLocalClassifyCounter()
	t.Cleanup(classify.Close)

	const threshold, window = 2, 60
	// executeThreshold builds tmpKey as group + "_" + value hash, and the Redis
	// backend finds the group's members by that prefix.
	const group = "TEST:parity:classgroup"
	localStore := &Ruleset{Cache: local, CacheForClassify: classify}
	values := []string{"a", "b", "a", "c", "d"}
	for i, value := range values {
		tmpKey := group + "_" + value
		redisHit, err := RedisFRQClassify(tmpKey, group, window, threshold)
		if err != nil {
			t.Fatalf("event %d: %v", i+1, err)
		}
		localHit, err := localStore.LocalCacheFRQClassify(tmpKey, group, window, threshold)
		if err != nil {
			t.Fatalf("event %d: %v", i+1, err)
		}
		if redisHit != localHit {
			t.Fatalf("event %d value %q: redis=%v local=%v", i+1, value, redisHit, localHit)
		}
	}
}

func hasTrue(values []bool) bool {
	for _, v := range values {
		if v {
			return true
		}
	}
	return false
}

// Use the actual Redis path, including the hashed group key, across rebuilds.
func TestThresholdRedisIdentityAcrossReload(t *testing.T) {
	mr := miniredis.RunT(t)
	if err := common.RedisInit(mr.Addr(), ""); err != nil {
		t.Fatal(err)
	}
	const a = `<threshold id="a" group_by="actor" range="60s">2</threshold>`
	const b = `<threshold id="b" group_by="actor" range="60s">2</threshold>`
	const c = `<threshold id="c" group_by="actor" range="60s">2</threshold>`
	build := func(body string) *Ruleset {
		return buildThresholdRuleset(t, `<root type="DETECTION"><rule id="r">`+body+`</rule></root>`)
	}
	event := map[string]any{"actor": "alice"}
	legacy := "F_" + common.XXHash64("TEST.RS:r|alice|")
	if err := mr.Set(legacy, "2"); err != nil {
		t.Fatal(err)
	}
	shared := build(a + `<checklist condition="a"/><checklist condition="a"/>`)
	if hits := shared.EngineCheck(event); len(hits) != 1 || mr.Exists(legacy) {
		t.Fatal("one declaration shared by two lists must consume the old Redis counter once")
	}

	// Seed only a. A newly inserted or reordered threshold must start empty.
	if err := mr.Set(legacy, "2"); err != nil {
		t.Fatal(err)
	}
	before := build(a + b)
	after := build(c + b + a)
	get := func(rs *Ruleset, id string) *Threshold {
		for _, th := range rs.Rules[0].ThresholdMap {
			if th.ID == id {
				return &th
			}
		}
		t.Fatalf("missing %s", id)
		return nil
	}
	eval := func(rs *Ruleset, id string) bool {
		return rs.executeThresholdNode(get(rs, id), "r", event, make(map[string]common.CheckCoreCache))
	}
	if eval(before, "a") || eval(before, "a") || eval(after, "c") || eval(after, "b") || !eval(after, "a") {
		t.Fatal("threshold state was reset or reassigned on insertion or reorder")
	}
	if v, _ := mr.Get(legacy); v != "2" {
		t.Fatal("multi-threshold rule inherited an ambiguous legacy counter")
	}
}

func TestThresholdIdentityIncludesNestedScope(t *testing.T) {
	const th = `<threshold group_by="it" range="60s">1</threshold>`
	iter := func(field string) string {
		return `<iterator type="ANY" field="` + field + `" variable="it">` + th + `</iterator>`
	}
	keys := func(body string) map[string]string {
		rs := buildThresholdRuleset(t, `<root type="DETECTION"><rule id="r">`+body+`</rule></root>`)
		out := map[string]string{}
		for _, it := range rs.Rules[0].IteratorMap {
			out[it.Field] = it.ThresholdNodes[0].GroupByID
		}
		return out
	}
	old := keys(iter("first") + iter("second"))
	newKeys := keys(iter("second") + iter("first"))
	if old["first"] == old["second"] || old["first"] != newKeys["first"] || old["second"] != newKeys["second"] {
		t.Fatalf("iterator thresholds moved: %v -> %v", old, newKeys)
	}
}
