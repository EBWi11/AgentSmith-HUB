package rules_engine

// Pins the contract behind the copy granularity of the write operations.
//
// A write only privatizes the maps on its own path and shares every other
// subtree with the caller. These tests make that contract observable:
//
//   - the caller's event is never mutated;
//   - sibling detections that hit the same event do not see each other's
//     writes, even when the shared part is a nested object;
//   - a second write inside the same rule keeps working on the already
//     privatized tree.

import (
	"reflect"
	"testing"
)

func TestCowWritesStayInsideTheirOwnResult(t *testing.T) {
	rs := buildRulesetFromXML(t, `<root type="DETECTION">
  <rule id="masked">
    <check type="EQU" field="request.headers.authorization">secret</check>
    <mask field="request.headers.authorization"/>
  </rule>
  <rule id="deleted">
    <check type="EQU" field="request.headers.authorization">secret</check>
    <del>request.headers.type</del>
  </rule>
  <rule id="appended">
    <check type="EQU" field="request.headers.authorization">secret</check>
    <append field="verdict">hit</append>
  </rule>
</root>`)

	input := map[string]interface{}{
		"request": map[string]interface{}{
			"headers": map[string]interface{}{"authorization": "secret", "type": "text"},
		},
	}
	got := rs.EngineCheck(input)
	if len(got) != 3 {
		t.Fatalf("expected three hits, got %d: %#v", len(got), got)
	}

	wantMasked := map[string]interface{}{
		"request": map[string]interface{}{
			"headers": map[string]interface{}{"authorization": "[REDACTED]", "type": "text"},
		},
	}
	wantDeleted := map[string]interface{}{
		"request": map[string]interface{}{
			"headers": map[string]interface{}{"authorization": "secret"},
		},
	}
	wantAppended := map[string]interface{}{
		"request": map[string]interface{}{
			"headers": map[string]interface{}{"authorization": "secret", "type": "text"},
		},
		"verdict": "hit",
	}

	// Every result also carries the hit-rule marker; compare only what each
	// operation is responsible for.
	for i, want := range []map[string]interface{}{wantMasked, wantDeleted, wantAppended} {
		for key, wantValue := range want {
			if gotValue := got[i][key]; !reflect.DeepEqual(gotValue, wantValue) {
				t.Fatalf("result %d field %q = %#v, want %#v", i, key, gotValue, wantValue)
			}
		}
	}

	// A mask must not leak into the sibling that reports the raw value.
	if headers, ok := got[2]["request"].(map[string]interface{})["headers"].(map[string]interface{}); !ok || headers["authorization"] != "secret" {
		t.Fatalf("sibling detection saw another rule's mask: %#v", got[2])
	}

	wantInput := map[string]interface{}{
		"request": map[string]interface{}{
			"headers": map[string]interface{}{"authorization": "secret", "type": "text"},
		},
	}
	if !reflect.DeepEqual(input, wantInput) {
		t.Fatalf("input was mutated: %#v", input)
	}
}

func TestCowSequentialWritesInOneRule(t *testing.T) {
	rs := buildRulesetFromXML(t, `<root type="DETECTION">
  <rule id="combo">
    <check type="EQU" field="a.b.c.flag">on</check>
    <mask field="a.b.c.token"/>
    <del>a.b.c.scratch</del>
    <append field="verdict">hit</append>
    <mask field="a.b.c.other"/>
  </rule>
</root>`)

	input := map[string]interface{}{
		"a": map[string]interface{}{
			"b": map[string]interface{}{
				"c": map[string]interface{}{
					"flag": "on", "token": "t0", "scratch": "s0", "other": "o0",
				},
			},
		},
	}
	got := rs.EngineCheck(input)
	if len(got) != 1 {
		t.Fatalf("expected one hit, got %d", len(got))
	}
	c := got[0]["a"].(map[string]interface{})["b"].(map[string]interface{})["c"].(map[string]interface{})
	if c["token"] != "[REDACTED]" || c["other"] != "[REDACTED]" {
		t.Fatalf("both masks must apply in order: %#v", c)
	}
	if _, present := c["scratch"]; present {
		t.Fatalf("del must apply on the privatized path: %#v", c)
	}
	if got[0]["verdict"] != "hit" {
		t.Fatalf("append must land on the result: %#v", got[0])
	}

	wantInput := map[string]interface{}{
		"a": map[string]interface{}{
			"b": map[string]interface{}{
				"c": map[string]interface{}{
					"flag": "on", "token": "t0", "scratch": "s0", "other": "o0",
				},
			},
		},
	}
	if !reflect.DeepEqual(input, wantInput) {
		t.Fatalf("input was mutated: %#v", input)
	}
}

// An EXCLUDE ruleset masks the shared event for later rules. The masked value
// must reach those rules while the caller's event stays untouched.
func TestCowExcludeMaskFeedsLaterRules(t *testing.T) {
	rs := buildRulesetFromXML(t, `<root type="EXCLUDE">
  <rule id="mask">
    <check type="EQU" field="user.token">abc</check>
    <mask field="user.token"/>
  </rule>
  <rule id="drop_redacted">
    <check type="EQU" field="user.token">[REDACTED]</check>
  </rule>
</root>`)

	input := map[string]interface{}{
		"user": map[string]interface{}{"token": "abc"},
	}
	if got := rs.EngineCheck(input); len(got) != 0 {
		t.Fatalf("the masked event must be dropped by the later rule, got %#v", got)
	}
	if input["user"].(map[string]interface{})["token"] != "abc" {
		t.Fatalf("input was mutated: %#v", input)
	}
}

// del on a path whose intermediate value is not an object must keep the old
// behaviour: the non-object key itself is removed at the last reachable level.
func TestCowDelNonObjectIntermediate(t *testing.T) {
	rs := buildRulesetFromXML(t, `<root type="DETECTION">
  <rule id="r">
    <check type="EQU" field="flag">on</check>
    <del>a.b.c</del>
  </rule>
</root>`)

	input := map[string]interface{}{
		"flag": "on",
		"a": map[string]interface{}{
			"b": "not-an-object",
			"z": 1,
		},
	}
	got := rs.EngineCheck(input)
	if len(got) != 1 {
		t.Fatalf("expected one hit, got %d", len(got))
	}
	a := got[0]["a"].(map[string]interface{})
	if _, present := a["b"]; present {
		t.Fatalf("del must drop the non-object key: %#v", a)
	}
	if a["z"] != 1 {
		t.Fatalf("del must not touch siblings: %#v", a)
	}
	if _, present := input["a"].(map[string]interface{})["b"]; !present {
		t.Fatalf("input was mutated: %#v", input)
	}
}

// mapIdentity lets the memo tests compare maps, which are not comparable.
func mapIdentity(m interface{}) uintptr {
	return reflect.ValueOf(m).Pointer()
}

// writeMemo must clone each level once per rule, and must never hand back a map
// that still belongs to the caller.
func TestWriteMemoReusesPrivatizedPath(t *testing.T) {
	input := map[string]interface{}{
		"request": map[string]interface{}{
			"headers": map[string]interface{}{"a": "1", "b": "2"},
		},
	}
	callerRoot := mapIdentity(input["request"])
	callerHeaders := mapIdentity(input["request"].(map[string]interface{})["headers"])

	memo := writeMemo{}
	first := memo.prepare(input, []string{"request", "headers", "a"}, 0)
	if mapIdentity(first["request"]) == callerRoot {
		t.Fatal("root clone must not share the caller's top-level map")
	}
	headers1 := mapIdentity(first["request"].(map[string]interface{})["headers"])
	if headers1 == callerHeaders {
		t.Fatal("the written prefix must not be shared with the caller")
	}

	second := memo.prepare(first, []string{"request", "headers", "b"}, 0)
	if mapIdentity(second["request"]) != mapIdentity(first["request"]) {
		t.Fatal("the root map must be reused for the second write")
	}
	if mapIdentity(second["request"].(map[string]interface{})["headers"]) != headers1 {
		t.Fatal("a second write under the same prefix must reuse the private map")
	}

	// A sibling prefix below the same parent still gets its own copy, but the
	// shared ancestor is not cloned again.
	third := memo.prepare(second, []string{"request", "headers", "c"}, 0)
	if mapIdentity(third["request"].(map[string]interface{})["headers"]) != headers1 {
		t.Fatal("unrelated key under the same prefix must reuse the private map")
	}
	if input["request"].(map[string]interface{})["headers"].(map[string]interface{})["a"] != "1" {
		t.Fatal("input mutated")
	}
}

// Replacing a top-level key invalidates everything recorded beneath it.
func TestWriteMemoInvalidateTop(t *testing.T) {
	input := map[string]interface{}{
		"a": map[string]interface{}{"b": map[string]interface{}{"x": "1"}},
	}
	memo := writeMemo{}
	memo.prepare(input, []string{"a", "b", "x"}, 0)

	// Simulate a top-level write replacing data["a"].
	memo.invalidateTop("a")
	callerSubtree := mapIdentity(input["a"].(map[string]interface{})["b"])
	next := memo.prepare(input, []string{"a", "b", "x"}, 0)
	if mapIdentity(next["a"].(map[string]interface{})["b"]) == callerSubtree {
		t.Fatal("after invalidation the subtree must be cloned again")
	}
}

// Deleting a path invalidates the memo entries at or below it, but not its
// ancestors.
func TestWriteMemoInvalidateUnder(t *testing.T) {
	memo := writeMemo{}
	for _, prefix := range [][]string{{"a"}, {"a", "b"}, {"a", "c"}, {"z"}} {
		memo.record(prefix)
	}
	memo.invalidateUnder([]string{"a", "b"})
	want := [][]string{{"a"}, {"a", "c"}, {"z"}}
	if memo.count != len(want) {
		t.Fatalf("count = %d, want %d", memo.count, len(want))
	}
	for i := range want {
		if !reflect.DeepEqual(memo.prefixes[i], want[i]) {
			t.Fatalf("prefix %d = %v, want %v", i, memo.prefixes[i], want[i])
		}
	}
	for i := memo.count; i < writeMemoMaxPrefixes; i++ {
		if memo.prefixes[i] != nil {
			t.Fatalf("stale prefix kept at %d: %v", i, memo.prefixes[i])
		}
	}
}

// A plugin returning a replacement root makes every recorded prefix stale.
func TestWriteMemoResetRooted(t *testing.T) {
	memo := writeMemo{}
	memo.prepare(map[string]interface{}{"a": map[string]interface{}{"b": 1}}, []string{"a", "b"}, 0)
	memo.resetRooted()
	if !memo.rooted || memo.count != 0 {
		t.Fatalf("resetRooted left rooted=%v count=%d", memo.rooted, memo.count)
	}
}

// A rule that masks many fields under one prefix must clone that prefix once and
// still produce exactly the same values.
func TestCowManyMasksSamePrefix(t *testing.T) {
	rs := buildRulesetFromXML(t, `<root type="EXCLUDE">
  <rule id="redact">
    <mask field="request.headers.authorization"/>
    <mask field="request.headers.cookie"/>
    <mask field="request.headers.x-api-key"/>
    <mask field="request.body.user.ssn"/>
  </rule>
</root>`)

	input := map[string]interface{}{
		"request": map[string]interface{}{
			"headers": map[string]interface{}{
				"authorization": "bearer", "cookie": "sid", "x-api-key": "k", "accept": "json",
			},
			"body": map[string]interface{}{
				"user": map[string]interface{}{"ssn": "123", "name": "alice"},
			},
		},
	}
	got := rs.EngineCheck(input)
	if len(got) != 1 {
		t.Fatalf("expected one result, got %d", len(got))
	}
	headers := got[0]["request"].(map[string]interface{})["headers"].(map[string]interface{})
	for _, key := range []string{"authorization", "cookie", "x-api-key"} {
		if headers[key] != "[REDACTED]" {
			t.Fatalf("%s = %#v, want redacted", key, headers[key])
		}
	}
	if headers["accept"] != "json" {
		t.Fatalf("unrelated header changed: %#v", headers)
	}
	user := got[0]["request"].(map[string]interface{})["body"].(map[string]interface{})["user"].(map[string]interface{})
	if user["ssn"] != "[REDACTED]" || user["name"] != "alice" {
		t.Fatalf("body redaction wrong: %#v", user)
	}

	// The caller's event keeps every original value.
	originalHeaders := input["request"].(map[string]interface{})["headers"].(map[string]interface{})
	if originalHeaders["authorization"] != "bearer" || originalHeaders["cookie"] != "sid" {
		t.Fatalf("input was mutated: %#v", originalHeaders)
	}
	if input["request"].(map[string]interface{})["body"].(map[string]interface{})["user"].(map[string]interface{})["ssn"] != "123" {
		t.Fatalf("input was mutated: %#v", input)
	}
}

// A top-level write that replaces a subtree must reset what the memo knows
// about that subtree. When the mask then finds a non-object ancestor, the
// engine's long-standing schema-drift rule applies: that ancestor is replaced
// with the default redaction. The memo must not change that outcome, resurrect
// the old subtree, or touch the caller's event.
func TestCowTopLevelReplaceThenMaskKeepsSchemaDriftSemantics(t *testing.T) {
	rs := buildRulesetFromXML(t, `<root type="DETECTION">
  <rule id="r">
    <check type="EQU" field="flag">on</check>
    <append field="request">replaced</append>
    <mask field="request.headers.authorization"/>
    <append field="verdict">hit</append>
  </rule>
</root>`)

	input := map[string]interface{}{
		"flag": "on",
		"request": map[string]interface{}{
			"headers": map[string]interface{}{"authorization": "secret"},
		},
	}
	got := rs.EngineCheck(input)
	if len(got) != 1 {
		t.Fatalf("expected one hit, got %d", len(got))
	}
	// Pre-existing mask behaviour: the first non-object ancestor is redacted.
	if got[0]["request"] != defaultMaskReplacement {
		t.Fatalf("request = %#v, want %q", got[0]["request"], defaultMaskReplacement)
	}
	if got[0]["verdict"] != "hit" {
		t.Fatalf("append after mask failed: %#v", got[0])
	}
	if input["request"].(map[string]interface{})["headers"].(map[string]interface{})["authorization"] != "secret" {
		t.Fatalf("input was mutated: %#v", input)
	}
}

// del of a parent followed by a mask below it must not panic and must not
// resurrect the deleted subtree.
func TestCowDelParentThenMaskChild(t *testing.T) {
	rs := buildRulesetFromXML(t, `<root type="DETECTION">
  <rule id="r">
    <check type="EQU" field="flag">on</check>
    <del>user</del>
    <mask field="user.token"/>
  </rule>
</root>`)

	input := map[string]interface{}{
		"flag": "on",
		"user": map[string]interface{}{"token": "abc"},
	}
	got := rs.EngineCheck(input)
	if len(got) != 1 {
		t.Fatalf("expected one hit, got %d", len(got))
	}
	if _, present := got[0]["user"]; present {
		t.Fatalf("deleted subtree came back: %#v", got[0])
	}
	if input["user"].(map[string]interface{})["token"] != "abc" {
		t.Fatalf("input was mutated: %#v", input)
	}
}
