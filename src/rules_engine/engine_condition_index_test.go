package rules_engine

// A checklist condition can be evaluated two ways: against a map of node-ID to
// result, or against a pre-resolved bool slice. The slice form exists only to
// avoid hashing IDs, so the two must agree on every input. These tests enumerate
// every assignment for a set of condition shapes and require identical answers.

import (
	"strings"
	"testing"
)

func indexedChecklist(t *testing.T, condition string, ids ...string) Checklist {
	t.Helper()
	cl := Checklist{Condition: condition}
	for _, id := range ids {
		cl.CheckNodes = append(cl.CheckNodes, CheckNodes{ID: id})
	}
	if err := cl.compileCondition(); err != nil {
		t.Fatalf("compileCondition(%q): %v", condition, err)
	}
	cl.compileIndexedCondition()
	return cl
}

func TestIndexedConditionMatchesMapEvaluation(t *testing.T) {
	ids := []string{"a", "b", "c", "d"}
	conditions := []string{
		"a",
		"not a",
		"a and b",
		"a or b",
		"not (a and b)",
		"not (a or b)",
		"(a and b) or (c and d)",
		"(a or b) and (c or d)",
		"a or b or c or d",
		"a and b and c and d",
		"not (a or b) and c",
		"a and not (b or c)",
		"((a and b) or c) and not d",
		"not a and not b and not c and not d",
	}

	for _, condition := range conditions {
		cl := indexedChecklist(t, condition, ids...)
		ast := cl.ConditionAST
		if ast.IndexedIDs == nil {
			t.Fatalf("%q: expected the condition to be indexed", condition)
		}
		if len(ast.IndexedIDs) != len(ids) {
			t.Fatalf("%q: indexed %d ids, want %d", condition, len(ast.IndexedIDs), len(ids))
		}

		for mask := 0; mask < 1<<len(ids); mask++ {
			named := make(map[string]bool, len(ids))
			for i, id := range ids {
				named[id] = mask&(1<<i) != 0
			}
			values := make([]bool, len(ast.IndexedIDs))
			for i, id := range ast.IndexedIDs {
				values[i] = named[id]
			}

			want := ast.ExprASTResult(ast.ExprAST, named)
			got := ast.ExprASTResultIndexed(ast.IndexedExpr, values)
			if got != want {
				t.Fatalf("%q mask=%04b: indexed=%t map=%t", condition, mask, got, want)
			}
		}
	}
}

// A reference the checklist never defines reads as false in both evaluators.
func TestIndexedConditionUnresolvedReference(t *testing.T) {
	cl := indexedChecklist(t, "a and missing", "a")
	ast := cl.ConditionAST
	values := []bool{true}
	if ast.ExprASTResultIndexed(ast.IndexedExpr, values) {
		t.Fatal("an unresolved reference must evaluate to false")
	}
	if ast.ExprASTResult(ast.ExprAST, map[string]bool{"a": true}) {
		t.Fatal("map evaluation must agree")
	}
}

// Duplicate IDs make position ambiguous, so the indexed form is not built.
func TestIndexedConditionSkippedForDuplicateIDs(t *testing.T) {
	cl := indexedChecklist(t, "a or b", "a", "a", "b")
	if cl.ConditionAST.IndexedIDs != nil {
		t.Fatal("duplicate node IDs must keep the map evaluator")
	}
}

// Thresholds occupy slots after the check nodes.
func TestIndexedConditionCoversThresholds(t *testing.T) {
	cl := Checklist{Condition: "a or t"}
	cl.CheckNodes = []CheckNodes{{ID: "a"}}
	cl.ThresholdNodes = []Threshold{{ID: "t"}}
	if err := cl.compileCondition(); err != nil {
		t.Fatal(err)
	}
	cl.compileIndexedCondition()

	ast := cl.ConditionAST
	if ast.IndexedIDs == nil || len(ast.IndexedIDs) != 2 {
		t.Fatalf("expected 2 indexed slots, got %v", ast.IndexedIDs)
	}
	if !strings.EqualFold(ast.IndexedIDs[0], "a") || !strings.EqualFold(ast.IndexedIDs[1], "t") {
		t.Fatalf("unexpected slot order: %v", ast.IndexedIDs)
	}

	// a=false, t=true must satisfy "a or t".
	if !ast.ExprASTResultIndexed(ast.IndexedExpr, []bool{false, true}) {
		t.Fatal("threshold slot must be reachable from the condition")
	}
	if ast.ExprASTResultIndexed(ast.IndexedExpr, []bool{false, false}) {
		t.Fatal("both false must not satisfy the condition")
	}
}
