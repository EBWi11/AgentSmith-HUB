package rules_engine

// Coverage of how a <checklist condition="..."> resolves a name.
//
// A condition may name its own checklist's nodes, or a rule-level element that
// carries an ID. A rule-level element named this way becomes an operand of the
// condition: it stops being a mandatory sequential step, and the checklist
// evaluates it in place. These tests pin that resolution for every element type
// and every place the element can be declared, plus the observable difference
// between "used as an operand" and "left as a mandatory step".

import (
	"errors"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// verifyRuleBody runs the full save path (validate + parse + build) on a single
// rule body.
func verifyRuleBody(t *testing.T, body string) error {
	t.Helper()
	_, err := verifyAndLoad(t, `<root type="DETECTION"><rule id="r">`+body+`</rule></root>`)
	return err
}

// buildRuleBody builds one rule and returns it for structural assertions.
func buildRuleBody(t *testing.T, body string) *Rule {
	t.Helper()
	rs := buildRulesetFromXML(t, `<root type="DETECTION"><rule id="r">`+body+`</rule></root>`)
	return &rs.Rules[0]
}

// queueSummary describes which operations actually run for a rule.
func queueSummary(rule *Rule) []string {
	out := make([]string, 0, len(*rule.Queue))
	for _, op := range *rule.Queue {
		switch op.Type {
		case T_Check:
			out = append(out, "check")
		case T_CheckList:
			out = append(out, "checklist")
		case T_Threshold:
			out = append(out, "threshold")
		case T_Iterator:
			out = append(out, "iterator")
		case T_Append:
			out = append(out, "append")
		case T_Modify:
			out = append(out, "modify")
		case T_Del:
			out = append(out, "del")
		case T_Mask:
			out = append(out, "mask")
		case T_Plugin:
			out = append(out, "plugin")
		case T_Sequence:
			out = append(out, "sequence")
		default:
			out = append(out, "other")
		}
	}
	return out
}

func TestConditionReferenceResolution(t *testing.T) {
	const (
		// The same element text serves both placements: written inside the
		// checklist it resolves locally, written directly under the rule it is
		// resolved by ID.
		checkNode = `<check id="guard" type="EQU" field="a">1</check>`
		threshold = `<threshold id="rate" group_by="actor" range="60s" local_cache="true">1</threshold>`
		iterator  = `<iterator type="ANY" field="items" variable="it"><check id="item_ok" type="EQU" field="it">ok</check></iterator>`
		otherList = `<checklist condition="p"><check id="p" type="EQU" field="x">1</check></checklist>`
	)
	cases := []struct {
		name string
		body string
		want string // "" means the rule must be accepted
	}{
		{
			name: "check declared in the same checklist",
			body: `<checklist condition="guard">` + checkNode + `</checklist>`,
		},
		{
			name: "threshold declared in the same checklist",
			body: `<checklist condition="rate">` + threshold + `</checklist>`,
		},
		{
			name: "iterator declared in the same checklist",
			body: `<checklist condition="item_ok">` + iterator + `</checklist>`,
		},
		{
			name: "rule-level check declared before the checklist",
			body: checkNode + `<checklist condition="guard"><check id="x" type="EQU" field="b">1</check></checklist>`,
		},
		{
			name: "rule-level check declared after the checklist",
			body: `<checklist condition="guard"><check id="x" type="EQU" field="b">1</check></checklist>` + checkNode,
		},
		{
			name: "rule-level threshold declared before the checklist",
			body: threshold + `<checklist condition="rate"><check id="x" type="EQU" field="b">1</check></checklist>`,
		},
		{
			name: "rule-level threshold declared after the checklist",
			body: `<checklist condition="rate"><check id="x" type="EQU" field="b">1</check></checklist>` + threshold,
		},
		{
			name: "rule-level iterator declared before the checklist",
			body: iterator + `<checklist condition="item_ok"><check id="x" type="EQU" field="b">1</check></checklist>`,
		},
		{
			name: "rule-level iterator declared after the checklist",
			body: `<checklist condition="item_ok"><check id="x" type="EQU" field="b">1</check></checklist>` + iterator,
		},
		{
			name: "rule-level iterator with two checks",
			body: `<iterator type="ANY" field="items" variable="it">` +
				`<check id="item_ok" type="EQU" field="it">ok</check>` +
				`<check type="EQU" field="it.kind">extra</check>` +
				`</iterator>` +
				`<checklist condition="item_ok"><check id="x" type="EQU" field="b">1</check></checklist>`,
			want: "exactly one <check>",
		},
		{
			name: "check declared in another checklist",
			body: otherList + `<checklist condition="p"><check id="x" type="EQU" field="b">1</check></checklist>`,
			want: "another <checklist>",
		},
		{
			name: "threshold declared in another checklist",
			body: `<checklist condition="q">` + threshold + `<check id="q" type="EQU" field="c">1</check></checklist>` +
				`<checklist condition="rate"><check id="x" type="EQU" field="b">1</check></checklist>`,
			want: "another <checklist>",
		},
		{
			name: "iterator declared in another checklist",
			body: `<checklist condition="q">` + iterator + `<check id="q" type="EQU" field="c">1</check></checklist>` +
				`<checklist condition="item_ok"><check id="x" type="EQU" field="b">1</check></checklist>`,
			want: "another <checklist>",
		},
		{
			name: "name that no element exposes",
			body: `<checklist condition="nope"><check id="x" type="EQU" field="b">1</check></checklist>`,
			want: "unknown checklist condition reference",
		},
		{
			name: "check and iterator exposing the same rule-level ID",
			body: `<check id="guard" type="EQU" field="a">1</check>` +
				`<iterator type="ANY" field="items" variable="it"><check id="guard" type="EQU" field="it">ok</check></iterator>` +
				`<checklist condition="guard"><check id="x" type="EQU" field="b">1</check></checklist>`,
			want: "rule-level elements expose this ID",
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
			// Every resolution failure must stay recognisable to the repair flow
			// that rewrites unknown checklist references.
			if tc.want != "" && tc.name != "name that no element exposes" {
				if !errors.Is(err, ErrUnknownConditionReference) {
					t.Fatalf("expected ErrUnknownConditionReference, got %v", err)
				}
			}
		})
	}
}

// A named rule-level element is an operand of the condition, so it must not run
// again as a mandatory step before the checklist.
func TestBoundOperandLeavesTheQueue(t *testing.T) {
	cases := []struct {
		name       string
		body       string
		wantQueue  []string
		wantChecks int
		wantThresh int
		wantIter   int
	}{
		{
			name:       "unreferenced rule-level check stays a step",
			body:       `<check id="guard" type="EQU" field="a">1</check><checklist condition="other"><check id="other" type="EQU" field="b">1</check></checklist>`,
			wantQueue:  []string{"check", "checklist"},
			wantChecks: 1,
		},
		{
			name:       "referenced rule-level check becomes an operand",
			body:       `<check id="guard" type="EQU" field="a">1</check><checklist condition="guard"><check id="other" type="EQU" field="b">1</check></checklist>`,
			wantQueue:  []string{"checklist"},
			wantChecks: 0,
		},
		{
			name:       "referenced rule-level threshold becomes an operand",
			body:       `<threshold id="rate" group_by="actor" range="60s" local_cache="true">1</threshold><checklist condition="rate or other"><check id="other" type="EQU" field="b">1</check></checklist>`,
			wantQueue:  []string{"checklist"},
			wantThresh: 0,
		},
		{
			name:      "referenced rule-level iterator becomes an operand",
			body:      `<iterator type="ANY" field="items" variable="it"><check id="item_ok" type="EQU" field="it">ok</check></iterator><checklist condition="item_ok"><check id="other" type="EQU" field="b">1</check></checklist>`,
			wantQueue: []string{"checklist"},
			wantIter:  1,
		},
		{
			name: "iterator written inside the checklist but not referenced stays a step",
			body: `<checklist condition="other"><iterator type="ANY" field="items" variable="it"><check id="item_ok" type="EQU" field="it">ok</check></iterator><check id="other" type="EQU" field="b">1</check></checklist>`,
			// Documented legacy behaviour: an unreferenced iterator is still a
			// required condition. It is queued before the checklist closes.
			wantQueue:  []string{"iterator", "checklist"},
			wantChecks: 0,
			wantIter:   1,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rule := buildRuleBody(t, tc.body)
			if got := queueSummary(rule); !slices.Equal(got, tc.wantQueue) {
				t.Errorf("queue = %v, want %v", got, tc.wantQueue)
			}
			if got := len(rule.CheckMap); got != tc.wantChecks {
				t.Errorf("rule-level checks = %d, want %d", got, tc.wantChecks)
			}
			if got := len(rule.ThresholdMap); got != tc.wantThresh {
				t.Errorf("rule-level thresholds = %d, want %d", got, tc.wantThresh)
			}
			if got := len(rule.IteratorMap); got != tc.wantIter {
				t.Errorf("iterators = %d, want %d", got, tc.wantIter)
			}
		})
	}
}

// A check lifted into a condition must behave as a peer of the other operands:
// OR short-circuits, and the check no longer gates the whole rule.
func TestReferencedCheckIsAnOperand(t *testing.T) {
	rule := buildRuleBody(t,
		`<check id="guard" type="EQU" field="a">1</check>`+
			`<checklist condition="guard or other"><check id="other" type="EQU" field="b">1</check></checklist>`)
	rs := &Ruleset{Rules: []Rule{*rule}, IsDetection: true, RulesetID: "T"}
	for _, tc := range []struct {
		name string
		data map[string]any
		want int
	}{
		{"operand matches alone", map[string]any{"a": "1", "b": "0"}, 1},
		{"the other operand matches alone", map[string]any{"a": "0", "b": "1"}, 1},
		{"neither matches", map[string]any{"a": "0", "b": "0"}, 0},
	} {
		if got := len(rs.EngineCheck(tc.data)); got != tc.want {
			t.Errorf("%s: hits = %d, want %d", tc.name, got, tc.want)
		}
	}
	// The field must still be reported as a hit field even though the check
	// moved out of the rule-level CheckMap.
	if !slices.Contains(rule.HitFields, "a") {
		t.Errorf("hit fields %v lost the referenced check field", rule.HitFields)
	}
}

// A rule-level iterator named by a condition reduces its items to one boolean.
func TestReferencedIteratorIsAnOperand(t *testing.T) {
	rs := buildRulesetFromXML(t, `<root type="DETECTION"><rule id="r">
		<iterator type="ANY" field="containers" variable="c">
			<check id="privileged" type="EQU" field="c.privileged">true</check>
		</iterator>
		<checklist condition="privileged or pod_privileged">
			<check id="pod_privileged" type="EQU" field="pod.privileged">true</check>
		</checklist>
	</rule></root>`)

	for _, tc := range []struct {
		name string
		data map[string]any
		want int
	}{
		{"second container", map[string]any{"containers": []any{
			map[string]any{"privileged": false}, map[string]any{"privileged": true},
		}}, 1},
		{"pod alone", map[string]any{"containers": []any{map[string]any{"privileged": false}},
			"pod": map[string]any{"privileged": true}}, 1},
		{"neither", map[string]any{"containers": []any{map[string]any{"privileged": false}},
			"pod": map[string]any{"privileged": false}}, 0},
		{"empty array", map[string]any{"containers": []any{}, "pod": map[string]any{"privileged": true}}, 1},
	} {
		if got := len(rs.EngineCheck(tc.data)); got != tc.want {
			t.Errorf("%s: hits = %d, want %d", tc.name, got, tc.want)
		}
	}
	// The iterator's own field and its inner check field must be reported even
	// though the iterator no longer runs as a rule-level step.
	for _, field := range []string{"containers", "c.privileged"} {
		if !slices.Contains(rs.Rules[0].HitFields, field) {
			t.Errorf("hit fields %v lost %q", rs.Rules[0].HitFields, field)
		}
	}
}

// A rule-level operand may be shared by several checklists.
func TestOperandSharedByTwoChecklists(t *testing.T) {
	cases := []struct {
		name      string
		body      string
		operandID string
		extra     string // assertion on the rule after binding
	}{
		{
			name:      "threshold",
			body:      `<threshold id="guard" group_by="actor" range="60s" local_cache="true">1</threshold>`,
			operandID: "guard",
			extra:     "shared-threshold",
		},
		{
			name:      "check",
			body:      `<check id="guard" type="EQU" field="g">true</check>`,
			operandID: "guard",
		},
		{
			name:      "iterator",
			body:      `<iterator type="ANY" field="items" variable="it"><check id="guard" type="EQU" field="it">ok</check></iterator>`,
			operandID: "guard",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rule := buildRuleBody(t, tc.body+
				`<checklist condition="`+tc.operandID+`"><check id="a" type="EQU" field="a">true</check></checklist>`+
				`<checklist condition="`+tc.operandID+`"><check id="b" type="EQU" field="b">true</check></checklist>`)
			// The operand leaves the queue, and both checklists keep their own
			// node plus the shared operand.
			if got := queueSummary(rule); !slices.Equal(got, []string{"checklist", "checklist"}) {
				t.Fatalf("queue = %v", got)
			}
			held := make([]string, 0, len(rule.ChecklistMap))
			for _, cl := range rule.ChecklistMap {
				held = append(held, cl.Condition+"="+strconv.Itoa(cl.nodeCount()))
			}
			sort.Strings(held)
			if !slices.Equal(held, []string{tc.operandID + "=2", tc.operandID + "=2"}) {
				t.Fatalf("checklist operands = %v, want each to hold one local check and the shared operand", held)
			}
			if len(rule.CheckMap) != 0 || len(rule.ThresholdMap) != 0 {
				t.Fatalf("a bound operand must leave the rule-level maps: checks=%d thresholds=%d",
					len(rule.CheckMap), len(rule.ThresholdMap))
			}
			if tc.extra == "shared-threshold" && !rule.hasSharedThresholds {
				t.Fatal("a threshold used by two checklists must be marked shared")
			}
		})
	}
}

// A local node wins over a rule-level element with the same ID.
func TestLocalOperandWinsOverRuleLevel(t *testing.T) {
	rule := buildRuleBody(t,
		`<checklist condition="rate"><check id="rate" type="EQU" field="a">1</check></checklist>`+
			`<threshold id="rate" group_by="actor" range="60s" local_cache="true">5</threshold>`)
	if got := queueSummary(rule); !slices.Equal(got, []string{"checklist", "threshold"}) {
		t.Fatalf("queue = %v, want the local check to resolve and the threshold to stay a step", got)
	}
	if len(rule.ThresholdMap) != 1 {
		t.Fatal("the rule-level threshold must keep running as a mandatory step")
	}
}

// Every queued operation has a definition, so a missing one means a reference
// was mis-resolved. It must fail the rule instead of silently passing it.
func TestMissingOperationFailsClosed(t *testing.T) {
	rs := &Ruleset{
		RulesetID:   "T",
		IsDetection: true,
		Rules: []Rule{{
			ID: "r",
			Queue: &[]EngineOperator{{Type: T_Check, ID: 99}, {Type: T_CheckList, ID: 99},
				{Type: T_Threshold, ID: 99}, {Type: T_Iterator, ID: 99}},
			CheckMap:     map[int]CheckNodes{},
			ChecklistMap: map[int]Checklist{},
			ThresholdMap: map[int]Threshold{},
			IteratorMap:  map[int]Iterator{},
		}},
	}
	rs.SetTestMode()
	if hits := rs.EngineCheck(map[string]any{"a": "1"}); len(hits) != 0 {
		t.Fatalf("a rule with unresolved operations must not match, got %v", hits)
	}
	if errs := rs.GetRuntimeErrors(); len(errs) == 0 {
		t.Fatal("a missing operation must be reported at runtime")
	}
	// The same miss through each executor must fail closed, not open.
	bare := &Rule{ID: "missing", CheckMap: map[int]CheckNodes{}, ChecklistMap: map[int]Checklist{},
		ThresholdMap: map[int]Threshold{}, IteratorMap: map[int]Iterator{}}
	if rs.executeCheck(bare, 42, nil, nil) {
		t.Error("missing check must fail closed")
	}
	if rs.executeCheckList(bare, 42, nil, nil, nil) {
		t.Error("missing checklist must fail closed")
	}
	if rs.executeThreshold(bare, 42, nil, nil) {
		t.Error("missing threshold must fail closed")
	}
	if rs.executeIterator(bare, 42, nil) {
		t.Error("missing iterator must fail closed")
	}
}

func TestLocalIDDoesNotHideRuleOperandFromSibling(t *testing.T) {
	const local = `<checklist condition="rate"><check id="rate" type="EQU" field="local">yes</check></checklist>`
	const sibling = `<checklist condition="ok and rate"><check id="ok" type="EQU" field="ok">yes</check></checklist>`
	const threshold = `<threshold id="rate" group_by="uid" range="60s" local_cache="true">1</threshold>`
	for _, body := range []string{local + sibling + threshold, threshold + sibling + local} {
		if err := verifyRuleBody(t, body); err != nil {
			t.Fatal(err)
		}
		rs := buildThresholdRuleset(t, `<root type="DETECTION"><rule id="r">`+body+`</rule></root>`)
		if got := thresholdHits(rs, 3, map[string]any{"local": "yes", "ok": "yes", "uid": "alice"}); !slices.Equal(got, []int{0, 1, 0}) {
			t.Fatalf("expected independent local check and rule threshold: %v", got)
		}
	}
}

func TestUnreferencedIteratorIDsStayPrivate(t *testing.T) {
	const guards = `<iterator type="ANY" field="first" variable="it"><check id="item" type="EQU" field="it">yes</check></iterator>
		<iterator type="ANY" field="second" variable="it"><check id="item" type="EQU" field="it">yes</check></iterator>`
	for _, condition := range []string{"", ` condition="ok"`} {
		body := `<checklist` + condition + `><check id="ok" type="EQU" field="ok">yes</check>` + guards + `</checklist>`
		if err := verifyRuleBody(t, body); err != nil {
			t.Fatal(err)
		}
		rs := buildRulesetFromXML(t, `<root type="DETECTION"><rule id="r">`+body+`</rule></root>`)
		for _, pair := range [][2]string{{"yes", "no"}, {"no", "yes"}, {"yes", "yes"}} {
			hits := rs.EngineCheck(map[string]any{"first": []string{pair[0]}, "second": []string{pair[1]}, "ok": "yes"})
			if (len(hits) == 1) != (pair[0] == "yes" && pair[1] == "yes") {
				t.Fatalf("guards %v produced %d hits", pair, len(hits))
			}
		}
	}
	if err := verifyRuleBody(t, `<checklist condition="item">`+guards+`</checklist>`); !errors.Is(err, ErrUnknownConditionReference) {
		t.Fatalf("expected recoverable ambiguous reference: %v", err)
	}
}
