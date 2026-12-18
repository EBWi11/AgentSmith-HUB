package rules_engine

import (
	"cmp"
	"encoding/xml"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf16"
)

// Keep the opening token, not the line where a nested parser finished reading.
// Nodes copied by condition binding retain the original declaration.
type xmlSource struct {
	parent               *xmlSource
	element, id, field   string
	line, column, offset int
}

func (d *XMLDecoder) position() *xmlSource {
	line, col := d.InputPos()
	return &xmlSource{line: line, column: col, offset: int(d.InputOffset())}
}

type sourceError struct {
	source *xmlSource
	err    error
}

func (e *sourceError) Error() string { return e.err.Error() }
func (e *sourceError) Unwrap() error { return e.err }

func atSource(src *xmlSource, err error) error {
	var located *sourceError
	if err == nil || src == nil || errors.As(err, &located) {
		return err
	}
	return &sourceError{src, err}
}

// ValidationError retains the original API fields for older editors.
type ValidationError struct {
	cause   error
	source  *xmlSource
	Line    int    `json:"line"`
	Column  int    `json:"column,omitempty"`
	RuleID  string `json:"rule_id,omitempty"`
	Element string `json:"element,omitempty"`
	Path    string `json:"path,omitempty"`
	Field   string `json:"field,omitempty"`
	Stage   string `json:"stage,omitempty"`
	Message string `json:"message"`
	Detail  string `json:"detail,omitempty"`
}

type ValidationWarning = ValidationError

func (v *ValidationResult) failure(stage string, err error) {
	d := ValidationError{cause: err, Stage: stage, Message: err.Error()}
	var located *sourceError
	if errors.As(err, &located) {
		d.source = located.source
	}
	// Older callers consume the parser's detail field directly.
	if stage == "parse" {
		d.Detail = d.Message
	}
	v.IsValid = false
	v.Errors = append(v.Errors, d)
}

// Include warnings from the plugin validator and preserve more specific
// locations already attached by a child validator.
func (v *ValidationResult) scope(src *xmlSource) func() {
	e, w := len(v.Errors), len(v.Warnings)
	return func() {
		for _, items := range [][]ValidationError{v.Errors[e:], v.Warnings[w:]} {
			for i := range items {
				if items[i].source == nil {
					items[i].source = src
				}
			}
		}
	}
}

func (d *ValidationError) locate() {
	if d.Stage == "" {
		d.Stage = "validate"
	}
	src := d.source
	if src == nil {
		return
	}
	d.Line, d.Column = src.line, src.column
	d.Element, d.Field = src.element, src.field
	if src.element == "" && src.parent != nil {
		d.Element, d.Field = src.parent.element, src.parent.field
	}
	var path []string
	for p := src; p != nil; p = p.parent {
		if p.element == "rule" && d.RuleID == "" {
			d.RuleID = p.id
		}
		if p.element == "" || p.element == "root" {
			continue
		}
		part := p.element
		if p.id != "" {
			part += fmt.Sprintf("[%q]", p.id)
		} else if p.element == "iterator" && p != src && p.field != "" {
			part += fmt.Sprintf("[%q]", p.field)
		}
		path = append(path, part)
	}
	slices.Reverse(path)
	d.Path = strings.Join(path, " / ")
	d.Detail = strings.TrimPrefix(d.Detail, "Rule ID: "+d.RuleID+", ")
	if d.Detail == "Rule ID: "+d.RuleID {
		d.Detail = ""
	}
}

func finalizeIssues(items []ValidationError, raw []byte) []ValidationError {
	for i := range items {
		items[i].locate()
	}
	slices.SortStableFunc(items, func(a, b ValidationError) int {
		return cmp.Or(cmp.Compare(a.Line, b.Line), cmp.Compare(a.Column, b.Column), cmp.Compare(a.Message, b.Message))
	})
	// encoding/xml counts bytes. Scan each line once in source order to
	// obtain Monaco's one-based UTF-16 columns even for minified documents.
	line, offset, column := 0, 0, 1
	for i := range items {
		src := items[i].source
		if src == nil {
			continue
		}
		if src.line != line {
			line, offset, column = src.line, src.offset-src.column+1, 1
		}
		if offset < 0 || src.offset < offset || src.offset > len(raw) {
			continue
		}
		for _, r := range string(raw[offset:src.offset]) {
			column += utf16.RuneLen(r)
		}
		offset = src.offset
		items[i].Column = column
	}
	return slices.CompactFunc(items, func(a, b ValidationError) bool {
		return a.source == b.source && a.Message == b.Message && a.Detail == b.Detail
	})
}

func (v *ValidationResult) finish(raw []byte) {
	v.Errors = finalizeIssues(v.Errors, raw)
	v.Warnings = finalizeIssues(v.Warnings, raw)
}

func (d ValidationError) Error() string {
	var parts []string
	if d.Line > 0 {
		pos := fmt.Sprintf("line %d", d.Line)
		if d.Column > 0 {
			pos += fmt.Sprintf(", column %d", d.Column)
		}
		parts = append(parts, pos)
	}
	if d.Path != "" {
		parts = append(parts, d.Path)
	}
	if d.Field != "" {
		parts = append(parts, fmt.Sprintf("field %q", d.Field))
	}
	parts = append(parts, d.Message)
	if d.Detail != "" && d.Detail != d.Message {
		parts = append(parts, d.Detail)
	}
	return strings.Join(parts, ": ")
}
func (d ValidationError) Unwrap() error { return d.cause }

func (d *XMLDecoder) start(t xml.StartElement, pos *xmlSource) {
	pos.parent = d.parent
	pos.element = t.Name.Local
	for _, a := range t.Attr {
		switch a.Name.Local {
		case "id":
			pos.id = strings.TrimSpace(a.Value)
		case "field":
			pos.field = strings.TrimSpace(a.Value)
		}
	}
	d.current = pos
}
