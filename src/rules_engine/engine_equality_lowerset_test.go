package rules_engine

// staticLowerSet replaces the candidate scan for large ASCII lists. EQU and
// NCS_EQU compare with strings.EqualFold, so the shortcut is only valid when
// fold equality and ASCII case folding coincide. These tests pin that boundary.

import (
	"strings"
	"testing"
)

func lowerSetCandidate() []string {
	return []string{
		"10.0.0.1", "10.0.0.2", "10.0.0.3", "10.0.0.4",
		"MiXeD.CaSe", "UPPER.ONLY", "lower.only", "172.16.0.1",
	}
}

func lowerSetNode(candidates []string) *CheckNodes {
	return &CheckNodes{
		Type:               "EQU",
		Logic:              "OR",
		Field:              "key",
		FieldList:          []string{"key"},
		DelimiterFieldList: candidates,
		CheckFunc:          EQU,
	}
}

func TestEqualityLowerSetMatchesScan(t *testing.T) {
	candidates := lowerSetCandidate()
	set := staticLowerSet(lowerSetNode(candidates))
	if set == nil {
		t.Fatal("expected an ASCII list to produce a lookup set")
	}

	fast := lowerSetNode(candidates)
	fast.valueLowerSet = set
	slow := lowerSetNode(candidates)

	fields := []string{
		"10.0.0.1",
		"10.0.0.1 ", // trailing space must not match
		"10.0.0.11",
		"",
		"MiXeD.CaSe",
		"mixed.case",
		"MIXED.CASE",
		"upper.only",
		"lower.only",
		"172.16.0.1",
		"0.0.0.0",
		// Non-ASCII: the shortcut must step aside and let EqualFold decide.
		"ſ",
		"İstanbul",
		"ΛΟΓΟΣ",
		"mixed.caſe",
		// Longer than the folding buffer: falls back to the scan.
		strings.Repeat("x", maxFoldBuffer+1),
		strings.Repeat("X", maxFoldBuffer+1),
	}

	for _, field := range fields {
		got := fast.anyCandidateMatches(field, nil, nil)
		want := slow.anyCandidateMatches(field, nil, nil)
		if got != want {
			t.Fatalf("field %q: lookup=%t scan=%t", field, got, want)
		}
	}
}

// A list containing any non-ASCII candidate must not use the shortcut.
func TestEqualityLowerSetDisabledForNonASCIICandidates(t *testing.T) {
	candidates := append(lowerSetCandidate(), "ſ")
	if set := staticLowerSet(lowerSetNode(candidates)); set != nil {
		t.Fatal("a non-ASCII candidate must disable the lookup set")
	}
}

// A small list keeps the scan: the set would cost more than it saves.
func TestEqualityLowerSetSkippedForSmallLists(t *testing.T) {
	if set := staticLowerSet(lowerSetNode([]string{"a", "b"})); set != nil {
		t.Fatal("a list below the threshold must not build a set")
	}
}

// A list with dynamic candidates must not use the shortcut.
func TestEqualityLowerSetDisabledForDynamicCandidates(t *testing.T) {
	candidates := append(lowerSetCandidate(), "_$expected")
	if set := staticLowerSet(lowerSetNode(candidates)); set != nil {
		t.Fatal("a dynamic candidate must disable the lookup set")
	}
}

// NCS_EQU uses the same comparison, so it gets the same shortcut.
func TestEqualityLowerSetCoversNCSEqual(t *testing.T) {
	node := lowerSetNode(lowerSetCandidate())
	node.Type = "NCS_EQU"
	if staticLowerSet(node) == nil {
		t.Fatal("NCS_EQU must also build a lookup set")
	}
}
