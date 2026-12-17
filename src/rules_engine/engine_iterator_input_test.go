package rules_engine

// Iterator input shapes and nesting.
//
// The guide documents four accepted input forms for the iterated field: a
// []interface{}, a []string, a []map[string]interface{}, and a JSON string that
// holds an array. Every other shape yields no match. These cases pin that and
// the nesting behaviour of the item value.

import (
	"testing"
)

func TestIteratorInputShapes(t *testing.T) {
	build := func(kind string) *Ruleset {
		return buildRulesetFromXML(t, `<root type="DETECTION"><rule id="r">
			<iterator type="`+kind+`" field="items" variable="it">
				<check type="EQU" field="it.v">1</check>
			</iterator>
		</rule></root>`)
	}
	items := []any{
		map[string]any{"v": "1"},
		map[string]any{"v": "2"},
	}
	all := []any{
		map[string]any{"v": "1"},
		map[string]any{"v": "1"},
	}

	cases := []struct {
		name string
		kind string
		data map[string]any
		want int
	}{
		{"object array ANY", "ANY", map[string]any{"items": items}, 1},
		{"object array ALL", "ALL", map[string]any{"items": all}, 1},
		{"object array ALL one bad", "ALL", map[string]any{"items": items}, 0},
		{"typed map slice", "ANY", map[string]any{"items": []map[string]any{{"v": "1"}}}, 1},
		{"missing field", "ANY", map[string]any{}, 0},
		{"null field", "ANY", map[string]any{"items": nil}, 0},
		{"empty array", "ANY", map[string]any{"items": []any{}}, 0},
		{"empty array ALL", "ALL", map[string]any{"items": []any{}}, 0},
		{"scalar not an array", "ANY", map[string]any{"items": "not-json"}, 0},
		{"number not an array", "ANY", map[string]any{"items": 42}, 0},
		{"object not an array", "ANY", map[string]any{"items": map[string]any{"v": "1"}}, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := len(build(tc.kind).EngineCheck(tc.data)); got != tc.want {
				t.Fatalf("hits = %d, want %d", got, tc.want)
			}
		})
	}
}

// A JSON string that decodes to an array is iterated after decoding.
func TestIteratorJSONStringArray(t *testing.T) {
	rs := buildRulesetFromXML(t, `<root type="DETECTION"><rule id="r">
		<iterator type="ALL" field="targets" variable="d">
			<check type="END" field="d">.com</check>
		</iterator>
	</rule></root>`)

	if got := len(rs.EngineCheck(map[string]any{"targets": `["a.com","b.com"]`})); got != 1 {
		t.Fatalf("a JSON array string should be iterated, got %d", got)
	}
	if got := len(rs.EngineCheck(map[string]any{"targets": `["a.com","b.org"]`})); got != 0 {
		t.Fatalf("one non-matching element should fail ALL, got %d", got)
	}
	if got := len(rs.EngineCheck(map[string]any{"targets": `{"a":1}`})); got != 0 {
		t.Fatalf("a JSON object is not an array, got %d", got)
	}
}

// Primitive string elements and nested paths inside objects.
func TestIteratorStringArrayAndNestedPaths(t *testing.T) {
	strings := buildRulesetFromXML(t, `<root type="DETECTION"><rule id="r">
		<iterator type="ANY" field="ips" variable="ip">
			<check type="START" field="ip">10.</check>
		</iterator>
	</rule></root>`)
	if got := len(strings.EngineCheck(map[string]any{"ips": []string{"8.8.8.8", "10.1.2.3"}})); got != 1 {
		t.Fatalf("a []string should be iterated, got %d", got)
	}
	if got := len(strings.EngineCheck(map[string]any{"ips": []string{"8.8.8.8"}})); got != 0 {
		t.Fatalf("no element matches, got %d", got)
	}

	nested := buildRulesetFromXML(t, `<root type="DETECTION"><rule id="r">
		<iterator type="ANY" field="items" variable="it">
			<check type="EQU" field="it.meta.tags">prod</check>
		</iterator>
	</rule></root>`)
	hit := []any{map[string]any{"meta": map[string]any{"tags": "prod"}}}
	miss := []any{map[string]any{"meta": map[string]any{"tags": "dev"}}, map[string]any{}}
	if got := len(nested.EngineCheck(map[string]any{"items": hit})); got != 1 {
		t.Fatalf("a nested item path should match, got %d", got)
	}
	if got := len(nested.EngineCheck(map[string]any{"items": miss})); got != 0 {
		t.Fatalf("a missing nested path must not match, got %d", got)
	}
}

// Two iterators in one rule: their variables do not leak into each other, and
// each is evaluated against the event's own field.
func TestTwoIteratorsInOneRule(t *testing.T) {
	rs := buildRulesetFromXML(t, `<root type="DETECTION"><rule id="r">
		<iterator type="ANY" field="a" variable="x">
			<check type="EQU" field="x">1</check>
		</iterator>
		<iterator type="ALL" field="b" variable="y">
			<check type="EQU" field="y">2</check>
		</iterator>
	</rule></root>`)

	data := map[string]any{"a": []any{"1"}, "b": []any{"2", "2"}}
	if got := len(rs.EngineCheck(data)); got != 1 {
		t.Fatalf("both iterators should hold, got %d", got)
	}
	data["b"] = []any{"2", "3"}
	if got := len(rs.EngineCheck(data)); got != 0 {
		t.Fatalf("the ALL iterator should fail, got %d", got)
	}
	data["b"] = []any{"2", "2"}
	data["a"] = []any{"9"}
	if got := len(rs.EngineCheck(data)); got != 0 {
		t.Fatalf("the ANY iterator should fail, got %d", got)
	}
}

// A checklist inside an iterator may use NOT and AND over its own operands, and
// the iterator aggregates the per-item result.
func TestChecklistInsideIteratorConditionOperators(t *testing.T) {
	rs := buildRulesetFromXML(t, `<root type="DETECTION"><rule id="r">
		<iterator type="ANY" field="items" variable="it">
			<checklist condition="is_big and not allowed">
				<check id="is_big" type="MT" field="it.size">100</check>
				<check id="allowed" type="INCL" field="it.name">allow</check>
			</checklist>
		</iterator>
	</rule></root>`)

	// Only an item that is big and not allowed satisfies the condition.
	if got := len(rs.EngineCheck(map[string]any{"items": []any{
		map[string]any{"size": "50", "name": "x"},
		map[string]any{"size": "500", "name": "allow"},
	}})); got != 0 {
		t.Fatalf("a small item and an allowed item must not match, got %d", got)
	}
	if got := len(rs.EngineCheck(map[string]any{"items": []any{
		map[string]any{"size": "50", "name": "x"},
		map[string]any{"size": "500", "name": "evil"},
	}})); got != 1 {
		t.Fatalf("the big non-allowed item should match, got %d", got)
	}
}
