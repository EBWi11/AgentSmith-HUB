package rules_engine

// Structural limits of the three containers a rule is built from.
//
// <checklist> and <iterator> are both parsed with a single "current" cursor, so
// before these tests a nested <checklist> silently replaced its parent (at rule
// level) or was silently dropped (inside an iterator). Either way the rule kept
// loading and evaluated something the author never wrote. These tests pin that
// the contradiction is now rejected, and that the legal nestings still load.

import (
	"strings"
	"testing"
)

func TestNestedChecklistIsRejected(t *testing.T) {
	cases := []struct {
		name string
		body string
	}{
		{
			name: "checklist inside checklist",
			body: `<checklist condition="a">
				<check id="a" type="EQU" field="x">1</check>
				<checklist condition="b"><check id="b" type="EQU" field="y">1</check></checklist>
			</checklist>`,
		},
		{
			name: "checklist inside checklist inside iterator",
			body: `<iterator type="ANY" field="items" variable="it">
				<checklist condition="a">
					<check id="a" type="EQU" field="it">ok</check>
					<checklist condition="b"><check id="b" type="EQU" field="it">x</check></checklist>
				</checklist>
			</iterator>`,
		},
		{
			name: "iterator inside iterator",
			body: `<iterator type="ANY" field="outer" variable="o">
				<iterator type="ANY" field="o" variable="i"><check type="EQU" field="i">x</check></iterator>
			</iterator>`,
		},
		{
			name: "iterator inside the checklist of an iterator",
			body: `<iterator type="ANY" field="outer" variable="o">
				<checklist>
					<check type="EQU" field="o">x</check>
					<iterator type="ANY" field="o" variable="i"><check type="EQU" field="i">y</check></iterator>
				</checklist>
			</iterator>`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			raw := `<root type="DETECTION"><rule id="r">` + tc.body + `</rule></root>`
			err := Verify("", raw)
			if err == nil {
				t.Fatal("expected the nested container to be rejected")
			}
			if !strings.Contains(err.Error(), "cannot be nested") {
				t.Fatalf("expected a nesting error, got %v", err)
			}
			// The rejected shape must not survive parsing either, so a caller
			// that skips verification cannot load a silently mangled rule.
			if _, parseErr := ParseRuleset([]byte(raw)); parseErr == nil {
				t.Fatal("ParseRuleset accepted a nested container")
			}
		})
	}
}

// The legal nestings must keep loading unchanged.
func TestLegalContainerNesting(t *testing.T) {
	cases := []struct {
		name string
		body string
	}{
		{
			name: "iterator inside checklist",
			body: `<checklist condition="any_item">
				<iterator type="ANY" field="items" variable="it"><check id="any_item" type="EQU" field="it">ok</check></iterator>
			</checklist>`,
		},
		{
			name: "checklist inside iterator",
			body: `<iterator type="ANY" field="items" variable="it">
				<checklist condition="a or b">
					<check id="a" type="EQU" field="it.k">a</check>
					<check id="b" type="EQU" field="it.k">b</check>
				</checklist>
			</iterator>`,
		},
		{
			name: "check and threshold inside iterator",
			body: `<iterator type="ANY" field="items" variable="it">
				<check type="EQU" field="it.k">a</check>
				<threshold group_by="it.k" range="60s" local_cache="true">1</threshold>
			</iterator>`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := verifyRuleBody(t, tc.body); err != nil {
				t.Fatalf("expected the nesting to load: %v", err)
			}
		})
	}
}

// An iterator whose name collides with a sibling node cannot be the operand the
// author meant, so it is rejected instead of quietly gating the checklist.
func TestIteratorOperandIDCollision(t *testing.T) {
	cases := []struct {
		name string
		body string
	}{
		{
			name: "collides with a local check",
			body: `<checklist condition="ready">
				<check id="ready" type="EQU" field="a">1</check>
				<iterator type="ANY" field="items" variable="it"><check id="ready" type="EQU" field="it">ok</check></iterator>
			</checklist>`,
		},
		{
			name: "collides with a local threshold",
			body: `<checklist condition="rate">
				<threshold id="rate" group_by="actor" range="60s" local_cache="true">1</threshold>
				<iterator type="ANY" field="items" variable="it"><check id="rate" type="EQU" field="it">ok</check></iterator>
			</checklist>`,
		},
		{
			name: "two iterators expose the same name",
			body: `<checklist condition="ready">
				<iterator type="ANY" field="items" variable="it"><check id="ready" type="EQU" field="it">ok</check></iterator>
				<iterator type="ALL" field="others" variable="o"><check id="ready" type="EQU" field="o">ok</check></iterator>
			</checklist>`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := verifyRuleBody(t, tc.body)
			if err == nil {
				t.Fatal("expected a duplicate condition ID error")
			}
			if !strings.Contains(err.Error(), "duplicate checklist condition ID") {
				t.Fatalf("expected a duplicate ID error, got %v", err)
			}
		})
	}
}
