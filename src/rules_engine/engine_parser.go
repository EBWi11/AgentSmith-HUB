package rules_engine

import (
	"AgentSmith-HUB/common"
	"AgentSmith-HUB/plugin"
	"encoding/xml"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"

	rure "github.com/BurntSushi/rure-go"
)

// XMLDecoder is a wrapper around xml.Decoder that tracks line numbers
type XMLDecoder struct {
	*xml.Decoder
	line            int
	parent, current *xmlSource
	readErr         error
	rootSeen        bool
}

// NewXMLDecoder creates a new XMLDecoder
func NewXMLDecoder(r io.Reader) *XMLDecoder {
	return &XMLDecoder{
		Decoder: xml.NewDecoder(r),
		line:    1,
	}
}

// Token enforces boundaries even for leaf operations which consume their own
// tokens. encoding/xml itself accepts multiple top-level elements.
func (d *XMLDecoder) Token() (xml.Token, error) {
	pos := d.position()
	d.line = pos.line
	token, err := d.Decoder.Token()
	if err != nil {
		if err != io.EOF {
			// Malformed XML may span several lines. Report the decoder's
			// actual failure position rather than the enclosing start tag.
			d.current = d.position()
			d.current.parent = d.parent
			d.readErr = err
		}
		return token, err
	}
	switch t := token.(type) {
	case xml.StartElement:
		name := t.Name.Local
		parent := ""
		d.start(t, pos)
		if d.parent != nil {
			parent = d.parent.element
		}
		if name == "mask" && parent != "rule" {
			return nil, fmt.Errorf("<mask> must be a direct child of <rule> at line %d", d.line)
		}
		switch parent {
		case "":
			if name != "root" || d.rootSeen {
				return nil, fmt.Errorf("expected a single <root> element at line %d", d.line)
			}
			d.rootSeen = true
		case "root":
			if name != "rule" {
				return nil, fmt.Errorf("unsupported element '<%s>' at root level at line %d", name, d.line)
			}
		case "check", "append", "modify", "threshold", "plugin", "del", "condition":
			return nil, fmt.Errorf("<%s> cannot contain <%s> at line %d", parent, name, d.line)
		default:
			if name == "root" || name == "rule" {
				return nil, fmt.Errorf("<%s> cannot be nested inside <%s> at line %d", name, parent, d.line)
			}
		}
		d.parent = d.current
	case xml.EndElement:
		d.current = d.parent
		d.parent = d.parent.parent
	}
	return token, nil
}

func ParseRuleset(rawRuleset []byte) (_ *Ruleset, parseErr error) {
	// Create a custom decoder that tracks line numbers
	content := string(rawRuleset)
	decoder := NewXMLDecoder(strings.NewReader(content))
	defer func() {
		if decoder.readErr != nil {
			parseErr = decoder.readErr
		}
		parseErr = atSource(decoder.current, parseErr)
	}()

	var ruleset Ruleset
	var currentRule *Rule
	var currentChecklist *Checklist
	var inChecklist bool
	var operatorIDCounter int
	for {
		token, err := decoder.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}

		switch element := token.(type) {
		case xml.StartElement:
			// Store line number for this element
			elementLine := decoder.line

			// A checklist only decides from checks, thresholds and iterators. A
			// write or side-effecting operation written inside one would be
			// hoisted to rule level and run before the checklist is evaluated.
			if inChecklist && element.Name.Local != "check" && element.Name.Local != "threshold" &&
				element.Name.Local != "iterator" && element.Name.Local != "checklist" {
				return nil, fmt.Errorf("unsupported element '<%s>' inside checklist in rule '%s' at line %d",
					element.Name.Local, currentRule.ID, elementLine)
			}

			switch element.Name.Local {
			case "root":
				// Parse root attributes with validation
				for _, attr := range element.Attr {
					switch attr.Name.Local {
					case "type":
						if attr.Value != "DETECTION" && attr.Value != "EXCLUDE" {
							return nil, fmt.Errorf("root type must be 'DETECTION' or 'EXCLUDE', got '%s' at line %d", attr.Value, elementLine)
						}
						ruleset.Type = attr.Value
						ruleset.IsDetection = strings.ToUpper(attr.Value) == "DETECTION"
					case "name":
						ruleset.Name = attr.Value
					case "author":
						ruleset.Author = attr.Value
					}
				}

			case "rule":
				// Start a new rule
				currentRule = &Rule{
					source:       decoder.current,
					Queue:        &[]EngineOperator{},
					ChecklistMap: make(map[int]Checklist),
					CheckMap:     make(map[int]CheckNodes),
					ThresholdMap: make(map[int]Threshold),
					IteratorMap:  make(map[int]Iterator),
					AppendsMap:   make(map[int]Append),
					PluginMap:    make(map[int]Plugin),
					ModifyMap:    make(map[int]Modify),
					DelMap:       make(map[int][][]string),
					SequenceMap:  make(map[int]Sequence),
				}

				// Parse rule attributes
				for _, attr := range element.Attr {
					switch attr.Name.Local {
					case "id":
						if strings.TrimSpace(attr.Value) == "" {
							return nil, fmt.Errorf("rule id cannot be empty at line %d", elementLine)
						}
						currentRule.ID = attr.Value
					case "name":
						currentRule.Name = attr.Value
					}
				}

				if currentRule.ID == "" {
					return nil, fmt.Errorf("rule id is required at line %d", elementLine)
				}

			case "checklist":
				if inChecklist {
					return nil, fmt.Errorf("<checklist> cannot be nested inside another <checklist> at line %d", elementLine)
				}
				if currentRule != nil {
					inChecklist = true
					currentChecklist = &Checklist{
						source:     decoder.current,
						CheckNodes: []CheckNodes{},
					}

					// Parse checklist attributes
					for _, attr := range element.Attr {
						if attr.Name.Local == "condition" {
							condition := strings.TrimSpace(attr.Value)
							if condition == "" {
								return nil, fmt.Errorf("checklist condition cannot be empty at line %d", elementLine)
							}
							currentChecklist.Condition = condition
							if err := currentChecklist.compileCondition(); err != nil {
								return nil, fmt.Errorf("%w at line %d", err, elementLine)
							}
						}
					}
				}

			case "check":
				if currentRule != nil {
					checkNode, err := parseCheckNode(element, decoder, elementLine)
					if err != nil {
						return nil, err
					}

					if inChecklist && currentChecklist != nil {
						// Add to current checklist
						currentChecklist.CheckNodes = append(currentChecklist.CheckNodes, checkNode)
					} else {
						// Standalone check node
						operatorIDCounter++
						currentRule.CheckMap[operatorIDCounter] = checkNode
						*currentRule.Queue = append(*currentRule.Queue, EngineOperator{
							Type: T_Check,
							ID:   operatorIDCounter,
						})
					}
				}

			case "threshold":
				if currentRule != nil {
					threshold, err := parseThreshold(element, decoder, elementLine)
					if err != nil {
						return nil, err
					}
					if inChecklist && currentChecklist != nil {
						// Add to current checklist
						currentChecklist.ThresholdNodes = append(currentChecklist.ThresholdNodes, threshold)
					} else {
						// Standalone threshold node
						operatorIDCounter++
						currentRule.ThresholdMap[operatorIDCounter] = threshold
						*currentRule.Queue = append(*currentRule.Queue, EngineOperator{
							Type: T_Threshold,
							ID:   operatorIDCounter,
						})
					}
				}
			case "iterator":
				if currentRule != nil {
					iterator, err := parseIterator(element, decoder, elementLine)
					if err != nil {
						return nil, err
					}
					operatorIDCounter++
					currentRule.IteratorMap[operatorIDCounter] = iterator
					if currentChecklist != nil {
						currentChecklist.declaredIterators = append(currentChecklist.declaredIterators, operatorIDCounter)
					}
					*currentRule.Queue = append(*currentRule.Queue, EngineOperator{
						Type: T_Iterator,
						ID:   operatorIDCounter,
					})
				}

			case "append":
				if currentRule != nil {
					appendOp, err := parseAppend(element, decoder, elementLine)
					if err != nil {
						return nil, err
					}

					operatorIDCounter++
					currentRule.AppendsMap[operatorIDCounter] = appendOp
					*currentRule.Queue = append(*currentRule.Queue, EngineOperator{
						Type: T_Append,
						ID:   operatorIDCounter,
					})
				}

			case "modify":
				if currentRule != nil {
					modifyOp, err := parseModify(element, decoder, elementLine)
					if err != nil {
						return nil, err
					}

					operatorIDCounter++
					currentRule.ModifyMap[operatorIDCounter] = modifyOp
					*currentRule.Queue = append(*currentRule.Queue, EngineOperator{
						Type: T_Modify,
						ID:   operatorIDCounter,
					})
				}

			case "mask":
				mask, err := parseMask(element, decoder, elementLine)
				if err != nil {
					return nil, err
				}
				if currentRule.MaskMap == nil {
					currentRule.MaskMap = make(map[int]Mask)
				}
				operatorIDCounter++
				currentRule.MaskMap[operatorIDCounter] = mask
				*currentRule.Queue = append(*currentRule.Queue, EngineOperator{Type: T_Mask, ID: operatorIDCounter})

			case "plugin":
				if currentRule != nil {
					plugin, err := parsePlugin(element, decoder, elementLine)
					if err != nil {
						return nil, err
					}

					operatorIDCounter++
					currentRule.PluginMap[operatorIDCounter] = plugin
					*currentRule.Queue = append(*currentRule.Queue, EngineOperator{
						Type: T_Plugin,
						ID:   operatorIDCounter,
					})
				}

			case "del":
				if currentRule != nil {
					delFields, err := parseDel(element, decoder, elementLine)
					if err != nil {
						return nil, err
					}

					operatorIDCounter++
					currentRule.DelMap[operatorIDCounter] = delFields
					*currentRule.Queue = append(*currentRule.Queue, EngineOperator{
						Type: T_Del,
						ID:   operatorIDCounter,
					})
				}

			case "sequence":
				if currentRule != nil {
					seq, err := parseSequence(element, decoder, elementLine)
					if err != nil {
						return nil, err
					}

					operatorIDCounter++
					seq.ordinal = len(currentRule.SequenceMap)
					currentRule.SequenceMap[operatorIDCounter] = seq
					*currentRule.Queue = append(*currentRule.Queue, EngineOperator{
						Type: T_Sequence,
						ID:   operatorIDCounter,
					})
				}

			default:
				// Handle unsupported elements
				if currentRule != nil {
					// Inside a rule, check for common mistakes
					if element.Name.Local == "node" {
						return nil, fmt.Errorf("unsupported element '<%s>' in rule '%s' at line %d. The 'node' tag has been deprecated, please use 'check' instead", element.Name.Local, currentRule.ID, elementLine)
					} else if element.Name.Local == "filter" {
						return nil, fmt.Errorf("unsupported element '<%s>' in rule '%s' at line %d. The 'filter' tag has been removed in the new syntax", element.Name.Local, currentRule.ID, elementLine)
					} else if inChecklist {
						return nil, fmt.Errorf("unsupported element '<%s>' inside checklist in rule '%s' at line %d", element.Name.Local, currentRule.ID, elementLine)
					} else {
						return nil, fmt.Errorf("unsupported element '<%s>' in rule '%s' at line %d", element.Name.Local, currentRule.ID, elementLine)
					}
				} else {
					// Outside of rules, only certain elements are allowed at root level
					return nil, fmt.Errorf("unsupported element '<%s>' at root level at line %d", element.Name.Local, elementLine)
				}
			}

		case xml.EndElement:
			switch element.Name.Local {
			case "checklist":
				if currentRule != nil && inChecklist && currentChecklist != nil {
					operatorIDCounter++
					currentRule.ChecklistMap[operatorIDCounter] = *currentChecklist
					*currentRule.Queue = append(*currentRule.Queue, EngineOperator{
						Type: T_CheckList,
						ID:   operatorIDCounter,
					})
					inChecklist = false
					currentChecklist = nil
				}

			case "rule":
				if currentRule != nil {
					currentRule.assignThresholdIDs()
					if err := currentRule.bindRuleOperands(); err != nil {
						return nil, err
					}
					currentRule.HitFields = collectHitFields(currentRule)
					currentRule.writeExtraCap = ruleWriteExtraCapacity(currentRule)
					ruleset.Rules = append(ruleset.Rules, *currentRule)
					currentRule = nil
				}
			}
		}
	}

	if !decoder.rootSeen {
		return nil, atSource(&xmlSource{line: 1, column: 1}, fmt.Errorf("missing <root> element at line 1"))
	}
	ruleset.RulesCount = len(ruleset.Rules)
	// Initialize ruleset status to stopped
	ruleset.Status = common.StatusStopped
	return &ruleset, nil
}

// Assign identities before binding copies a threshold into several checklists.
// Only equivalent declarations in the same scope need an occurrence number.
// Inserting or moving an unrelated declaration must not redirect Redis counts.
func (rule *Rule) assignThresholdIDs() {
	seen := make(map[string]int)
	assign := func(scope string, th *Threshold) {
		rule.thresholdCount++
		key := common.XXHash64(fmt.Sprintf("%q:%q:%q:%q:%q:%q:%d:%t",
			scope, th.ID, th.group_by, th.Range, th.CountType, th.CountField, th.Value, th.LocalCache))
		seen[key]++
		th.counterID = key + ":" + strconv.Itoa(seen[key])
	}
	assignList := func(scope string, thresholds []Threshold) {
		for i := range thresholds {
			assign(scope, &thresholds[i])
		}
	}
	for _, op := range *rule.Queue {
		switch op.Type {
		case T_Threshold:
			th := rule.ThresholdMap[op.ID]
			assign("rule", &th)
			rule.ThresholdMap[op.ID] = th
		case T_CheckList:
			assignList("checklist", rule.ChecklistMap[op.ID].ThresholdNodes)
		case T_Iterator:
			it := rule.IteratorMap[op.ID]
			scope := fmt.Sprintf("iterator:%q:%q:%q", it.Field, it.Variable, it.Type)
			assignList(scope, it.ThresholdNodes)
			for _, cl := range it.Checklists {
				assignList(scope+":checklist", cl.ThresholdNodes)
			}
		case T_Sequence:
			seq := rule.SequenceMap[op.ID]
			for _, id := range seq.EventOrder {
				ev := seq.Events[id]
				scope := fmt.Sprintf("event:%q:%q", seq.ConditionExpr, id)
				assignList(scope, ev.Thresholds)
				for _, cl := range ev.Checklists {
					assignList(scope+":checklist", cl.ThresholdNodes)
				}
			}
		}
	}
}

// Resolve each condition in document order, looking first in its own
// checklist, then at direct children of the rule. Sibling declarations are
// useful for diagnostics only and must never hide a rule-level candidate.
func (rule *Rule) bindRuleOperands() error {
	if len(rule.ChecklistMap) == 0 {
		return nil
	}

	nested := make(map[int]bool)
	private := make(map[string]bool)
	for _, cl := range rule.ChecklistMap {
		for _, node := range cl.CheckNodes {
			private[node.ID] = true
		}
		for _, th := range cl.ThresholdNodes {
			private[th.ID] = true
		}
		for _, op := range cl.declaredIterators {
			nested[op] = true
			for _, node := range rule.IteratorMap[op].CheckNodes {
				private[node.ID] = true
			}
		}
	}

	globals := make(map[string][]EngineOperator)
	for _, op := range *rule.Queue {
		switch op.Type {
		case T_Check:
			id := rule.CheckMap[op.ID].ID
			globals[id] = append(globals[id], op)
		case T_Threshold:
			id := rule.ThresholdMap[op.ID].ID
			globals[id] = append(globals[id], op)
		case T_Iterator:
			if !nested[op.ID] {
				for _, node := range rule.IteratorMap[op.ID].CheckNodes {
					globals[node.ID] = append(globals[node.ID], op)
				}
			}
		}
	}

	targets := make(map[EngineOperator][]int)
	for _, op := range *rule.Queue {
		if op.Type != T_CheckList {
			continue
		}
		cl := rule.ChecklistMap[op.ID]
		if cl.ConditionAST == nil {
			continue
		}
		local, err := cl.conditionIDs()
		if err != nil {
			return atSource(cl.source, fmt.Errorf("rule %q, line %d: %w", rule.ID, cl.source.line, err))
		}
		// Unreferenced iterators remain mandatory guards. Their per-item
		// names are private, so reusing one is not a binding conflict.
		for _, iterOp := range cl.declaredIterators {
			iter := rule.IteratorMap[iterOp]
			for _, node := range iter.CheckNodes {
				id := node.ID
				if !cl.ConditionAST.AllLiteral[id] {
					continue
				}
				if local[id] {
					return rule.referenceError(op.ID, id, "duplicate checklist condition ID")
				}
				if reason := iteratorNotLiftable(iter); reason != "" {
					return rule.referenceError(op.ID, id, reason)
				}
				local[id] = true
				key := EngineOperator{Type: T_Iterator, ID: iterOp}
				targets[key] = append(targets[key], op.ID)
			}
		}
		for _, token := range cl.ConditionAST.Tokens {
			id := token.Data
			if token.Type != Literal || local[id] {
				continue
			}
			candidates := globals[id]
			switch len(candidates) {
			case 0:
				if private[id] {
					return rule.referenceError(op.ID, id, "the ID belongs to another <checklist>")
				}
				// Leave typos to validateConditionReferences.
				continue
			case 1:
				candidate := candidates[0]
				if candidate.Type == T_Iterator {
					if reason := iteratorNotLiftable(rule.IteratorMap[candidate.ID]); reason != "" {
						return rule.referenceError(op.ID, id, reason)
					}
				}
				targets[candidate] = append(targets[candidate], op.ID)
				local[id] = true // repeated literals use the same result
			default:
				return rule.referenceError(op.ID, id, fmt.Sprintf("%d rule-level elements expose this ID", len(candidates)))
			}
		}
	}
	if len(targets) == 0 {
		return nil
	}

	// Move bound steps into their checklists exactly once, preserving
	// declaration order and the original queue position of all other steps.
	for _, op := range *rule.Queue {
		lists := targets[op]
		if len(lists) == 0 {
			continue
		}
		for _, target := range lists {
			cl := rule.ChecklistMap[target]
			switch op.Type {
			case T_Check:
				cl.CheckNodes = append(cl.CheckNodes, rule.CheckMap[op.ID])
			case T_Threshold:
				th := rule.ThresholdMap[op.ID]
				th.shared = len(lists) > 1
				rule.hasSharedThresholds = rule.hasSharedThresholds || th.shared
				cl.ThresholdNodes = append(cl.ThresholdNodes, th)
			case T_Iterator:
				id := rule.IteratorMap[op.ID].CheckNodes[0].ID
				cl.iterators = append(cl.iterators, checklistIterator{id: id, operationID: op.ID})
			}
			rule.ChecklistMap[target] = cl
		}
		switch op.Type {
		case T_Check:
			delete(rule.CheckMap, op.ID)
		case T_Threshold:
			delete(rule.ThresholdMap, op.ID)
		}
	}
	*rule.Queue = slices.DeleteFunc(*rule.Queue, func(op EngineOperator) bool {
		return len(targets[op]) != 0
	})
	return nil
}

// iteratorNotLiftable explains why an iterator cannot supply one boolean to a
// condition, or returns "" when it can.
func iteratorNotLiftable(iter Iterator) string {
	// Multiple per-item tests cannot be lifted independently: they must still
	// match the same array element, so the iterator keeps running whole.
	if len(iter.CheckNodes) != 1 || len(iter.ThresholdNodes) != 0 || len(iter.Checklists) != 0 {
		return "<iterator> can only be referenced by a condition when it contains exactly one <check>"
	}
	return ""
}

// Keep binding errors recognizable by the cluster's configuration repair path.
func (rule *Rule) referenceError(op int, id, detail string) error {
	src := rule.ChecklistMap[op].source
	return atSource(src, fmt.Errorf("%w %q (rule %q, line %d): %s", ErrUnknownConditionReference, id, rule.ID, src.line, detail))
}

func parseIterator(element xml.StartElement, decoder *XMLDecoder, elementLine int) (Iterator, error) {
	iterator := Iterator{source: decoder.current}

	// Parse attributes with validation
	for _, attr := range element.Attr {
		switch attr.Name.Local {
		case "type":
			iteratorType := strings.TrimSpace(attr.Value)
			if iteratorType != "ANY" && iteratorType != "ALL" {
				return iterator, fmt.Errorf("iterator type must be 'ANY' or 'ALL', got '%s' at line %d", iteratorType, elementLine)
			}
			iterator.Type = iteratorType
		case "field":
			field := strings.TrimSpace(attr.Value)
			if field == "" {
				return iterator, fmt.Errorf("iterator field cannot be empty at line %d", elementLine)
			}
			iterator.Field = field
		case "variable":
			variable := strings.TrimSpace(attr.Value)
			if variable == "" {
				return iterator, fmt.Errorf("iterator variable cannot be empty at line %d", elementLine)
			}

			// Validate variable name format
			if valid, errMsg := isValidVariableName(variable); !valid {
				return iterator, fmt.Errorf("invalid iterator variable name '%s' at line %d: %s", variable, elementLine, errMsg)
			}

			iterator.Variable = variable
		}
	}

	// Validate required attributes
	if iterator.Type == "" {
		return iterator, fmt.Errorf("iterator type is required at line %d", elementLine)
	}
	if iterator.Field == "" {
		return iterator, fmt.Errorf("iterator field is required at line %d", elementLine)
	}
	if iterator.Variable == "" {
		return iterator, fmt.Errorf("iterator variable is required at line %d", elementLine)
	}

	// Parse nested elements (check nodes, threshold nodes, and checklists)
	for {
		token, err := decoder.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return iterator, err
		}

		switch t := token.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "check":
				// Parse check node within iterator
				checkNode, err := parseCheckNode(t, decoder, decoder.line)
				if err != nil {
					return iterator, err
				}
				iterator.CheckNodes = append(iterator.CheckNodes, checkNode)
			case "iterator":
				return iterator, fmt.Errorf("<iterator> cannot be nested inside another <iterator> at line %d", decoder.line)
			case "threshold":
				// Parse threshold node within iterator
				threshold, err := parseThreshold(t, decoder, decoder.line)
				if err != nil {
					return iterator, err
				}
				iterator.ThresholdNodes = append(iterator.ThresholdNodes, threshold)
			case "checklist":
				cl, err := parseIteratorChecklist(t, decoder, decoder.line)
				if err != nil {
					return iterator, err
				}
				iterator.Checklists = append(iterator.Checklists, cl)
			default:
				// An operation written inside an iterator would be hoisted to
				// rule level and run against the event instead of the item, so
				// reject anything that cannot be part of the per-item test.
				return iterator, fmt.Errorf("unsupported element '<%s>' inside <iterator> at line %d", t.Name.Local, decoder.line)
			}
		case xml.EndElement:
			if t.Name.Local == "iterator" {
				// Validate that iterator has at least one check node or threshold node or checklist
				if len(iterator.CheckNodes) == 0 && len(iterator.ThresholdNodes) == 0 && len(iterator.Checklists) == 0 {
					return iterator, fmt.Errorf("iterator must have at least one check node or threshold node at line %d", elementLine)
				}
				return iterator, nil
			}
		}
	}

	return iterator, fmt.Errorf("unexpected end of iterator element at line %d", elementLine)
}

// parseIteratorChecklist parses a checklist element specifically within an iterator context
func parseIteratorChecklist(element xml.StartElement, decoder *XMLDecoder, elementLine int) (Checklist, error) {
	checklist := Checklist{source: decoder.current}

	// Parse checklist attributes
	for _, attr := range element.Attr {
		if attr.Name.Local == "condition" {
			condition := strings.TrimSpace(attr.Value)
			if condition == "" {
				return checklist, fmt.Errorf("checklist condition cannot be empty at line %d", elementLine)
			}
			checklist.Condition = condition
			if err := checklist.compileCondition(); err != nil {
				return checklist, fmt.Errorf("%w at line %d", err, elementLine)
			}
		}
	}

	// Parse nested elements inside checklist
	for {
		token, err := decoder.Token()
		if err != nil {
			return checklist, err
		}

		switch t := token.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "check":
				checkNode, err := parseCheckNode(t, decoder, decoder.line)
				if err != nil {
					return checklist, err
				}
				checklist.CheckNodes = append(checklist.CheckNodes, checkNode)
			case "threshold":
				threshold, err := parseThreshold(t, decoder, decoder.line)
				if err != nil {
					return checklist, err
				}
				checklist.ThresholdNodes = append(checklist.ThresholdNodes, threshold)
			case "checklist":
				return checklist, fmt.Errorf("<checklist> cannot be nested inside another <checklist> at line %d", decoder.line)
			case "iterator":
				return checklist, fmt.Errorf("<iterator> cannot be nested inside a <checklist> here; declare it in the rule or in the enclosing <checklist> at line %d", decoder.line)
			default:
				return checklist, fmt.Errorf("unsupported element '<%s>' inside <checklist> at line %d", t.Name.Local, decoder.line)
			}
		case xml.EndElement:
			if t.Name.Local == "checklist" {
				if len(checklist.CheckNodes) == 0 && len(checklist.ThresholdNodes) == 0 {
					return checklist, fmt.Errorf("checklist must have at least one check node or threshold node at line %d", elementLine)
				}
				if err := checklist.validateConditionReferences(); err != nil {
					return checklist, fmt.Errorf("%w at line %d", err, elementLine)
				}
				return checklist, nil
			}
		}
	}
}

// parseSequence parses a <sequence> element and its nested <event> and <condition> children.
func parseSequence(element xml.StartElement, decoder *XMLDecoder, elementLine int) (Sequence, error) {
	seq := Sequence{
		source: decoder.current,
		Events: make(map[string]*EventDef),
	}

	// Parse <sequence> attributes
	for _, attr := range element.Attr {
		switch attr.Name.Local {
		case "within":
			within := strings.TrimSpace(attr.Value)
			if within == "" {
				return seq, fmt.Errorf("sequence 'within' attribute cannot be empty at line %d", elementLine)
			}
			seq.Within = within
		case "group_by":
			groupBy := strings.TrimSpace(attr.Value)
			if groupBy != "" {
				if !hasGroupField(groupBy) {
					return seq, fmt.Errorf("sequence group_by cannot be empty at line %d", elementLine)
				}
				seq.GroupBy = groupBy
			}
		case "local_cache":
			val := strings.TrimSpace(strings.ToLower(attr.Value))
			if val != "" && val != "true" && val != "false" {
				return seq, fmt.Errorf("sequence local_cache must be 'true' or 'false', got '%s' at line %d", val, elementLine)
			}
			seq.LocalCache = val == "true"
		case "compress":
			return seq, fmt.Errorf("sequence attribute 'compress' has been removed (compression is always enabled) at line %d", elementLine)
		}
	}

	if seq.Within == "" {
		return seq, fmt.Errorf("sequence 'within' attribute is required at line %d", elementLine)
	}

	// Parse nested elements
	for {
		token, err := decoder.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return seq, err
		}

		switch t := token.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "event":
				eventDef, err := parseSequenceEvent(t, decoder, decoder.line)
				if err != nil {
					return seq, err
				}
				if eventDef.ID == "" {
					return seq, fmt.Errorf("event 'id' attribute is required at line %d", decoder.line)
				}
				if _, exists := seq.Events[eventDef.ID]; exists {
					return seq, fmt.Errorf("duplicate event id '%s' in sequence at line %d", eventDef.ID, eventDef.source.line)
				}
				seq.Events[eventDef.ID] = &eventDef
				seq.EventOrder = append(seq.EventOrder, eventDef.ID)
			case "condition":
				if seq.ConditionExpr != "" {
					return seq, fmt.Errorf("duplicate <condition> in sequence at line %d", decoder.line)
				}
				seq.conditionSource = decoder.current
				// Parse <condition> text content
				var condBuf strings.Builder
				for {
					inner, err := decoder.Token()
					if err != nil {
						return seq, err
					}
					switch v := inner.(type) {
					case xml.CharData:
						condBuf.Write(v)
					case xml.EndElement:
						if v.Name.Local == "condition" {
							goto conditionDone
						}
					}
				}
			conditionDone:
				condExpr := strings.TrimSpace(condBuf.String())
				if condExpr == "" {
					return seq, fmt.Errorf("sequence condition expression cannot be empty at line %d", seq.conditionSource.line)
				}
				seq.ConditionExpr = condExpr
			default:
				return seq, fmt.Errorf("unsupported element '<%s>' inside <sequence> at line %d", t.Name.Local, decoder.line)
			}
		case xml.EndElement:
			if t.Name.Local == "sequence" {
				// Validate minimum requirements
				if len(seq.Events) < 2 {
					return seq, fmt.Errorf("sequence must contain at least 2 event definitions at line %d", elementLine)
				}
				if seq.ConditionExpr == "" {
					return seq, fmt.Errorf("sequence must contain a <condition> element at line %d", elementLine)
				}
				return seq, nil
			}
		}
	}

	return seq, fmt.Errorf("unexpected end of sequence element at line %d", elementLine)
}

// parseSequenceEvent parses an <event> element within a <sequence>.
func parseSequenceEvent(element xml.StartElement, decoder *XMLDecoder, elementLine int) (EventDef, error) {
	eventDef := EventDef{source: decoder.current}

	// Parse <event> attributes
	for _, attr := range element.Attr {
		switch attr.Name.Local {
		case "id":
			id := strings.TrimSpace(attr.Value)
			if id == "" {
				return eventDef, fmt.Errorf("event 'id' attribute cannot be empty at line %d", elementLine)
			}
			if !isValidCEPEventID(id) {
				return eventDef, fmt.Errorf("event id '%s' contains invalid characters (only alphanumeric, underscore, hyphen allowed) at line %d", id, elementLine)
			}
			// Reject event IDs that clash with CEP condition operators
			lower := strings.ToLower(id)
			if lower == "and" || lower == "or" || lower == "not" {
				return eventDef, fmt.Errorf("event id '%s' conflicts with reserved keyword at line %d", id, elementLine)
			}
			eventDef.ID = id
		case "event_time":
			et := strings.TrimSpace(attr.Value)
			if et != "" {
				eventDef.EventTime = et
			}
		case "group_by":
			gb := strings.TrimSpace(attr.Value)
			if gb != "" {
				if !hasGroupField(gb) {
					return eventDef, fmt.Errorf("event group_by cannot be empty at line %d", elementLine)
				}
				eventDef.GroupBy = gb
			}
		}
	}

	if eventDef.ID == "" {
		return eventDef, fmt.Errorf("event 'id' attribute is required at line %d", elementLine)
	}

	// Parse nested elements (check, checklist, threshold, append)
	for {
		token, err := decoder.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return eventDef, err
		}

		switch t := token.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "check":
				checkNode, err := parseCheckNode(t, decoder, decoder.line)
				if err != nil {
					return eventDef, err
				}
				eventDef.CheckNodes = append(eventDef.CheckNodes, checkNode)
			case "checklist":
				cl, err := parseIteratorChecklist(t, decoder, decoder.line)
				if err != nil {
					return eventDef, err
				}
				eventDef.Checklists = append(eventDef.Checklists, cl)
			case "threshold":
				threshold, err := parseThreshold(t, decoder, decoder.line)
				if err != nil {
					return eventDef, err
				}
				eventDef.Thresholds = append(eventDef.Thresholds, threshold)
			case "append":
				appendOp, err := parseAppend(t, decoder, decoder.line)
				if err != nil {
					return eventDef, err
				}
				eventDef.Appends = append(eventDef.Appends, appendOp)
			default:
				return eventDef, fmt.Errorf("unsupported element '<%s>' inside <event> at line %d", t.Name.Local, decoder.line)
			}
		case xml.EndElement:
			if t.Name.Local == "event" {
				// Validate that event has at least one matching criterion
				if len(eventDef.CheckNodes) == 0 && len(eventDef.Checklists) == 0 && len(eventDef.Thresholds) == 0 {
					return eventDef, fmt.Errorf("event '%s' must have at least one check, checklist, or threshold at line %d", eventDef.ID, elementLine)
				}
				return eventDef, nil
			}
		}
	}

	return eventDef, fmt.Errorf("unexpected end of event element at line %d", elementLine)
}

func parseCheckNode(element xml.StartElement, decoder *XMLDecoder, elementLine int) (CheckNodes, error) {
	checkNode := CheckNodes{source: decoder.current}

	// Parse attributes with validation
	for _, attr := range element.Attr {
		switch attr.Name.Local {
		case "type":
			checkType := strings.TrimSpace(attr.Value)
			if checkType == "" {
				return checkNode, fmt.Errorf("check type cannot be empty at line %d", elementLine)
			}
			// Normalize the substring aliases used by bundled rules.
			switch checkType {
			case "EXCL":
				checkType = "NI"
			case "CONTAINS":
				checkType = "INCL"
			}
			checkNode.Type = checkType
		case "field":
			checkNode.Field = strings.TrimSpace(attr.Value)
		case "id":
			checkNode.ID = strings.TrimSpace(attr.Value)
		case "logic":
			logic := strings.TrimSpace(attr.Value)
			checkNode.Logic = strings.ToUpper(logic)
			if checkNode.Logic != "" && checkNode.Logic != "OR" && checkNode.Logic != "AND" {
				return checkNode, fmt.Errorf("check logic must be 'OR' or 'AND', got '%s' at line %d", logic, elementLine)
			}
		case "delimiter":
			checkNode.Delimiter = attr.Value
		}
	}

	// Validate required attributes
	if checkNode.Type == "" {
		return checkNode, fmt.Errorf("check type is required at line %d", elementLine)
	}

	var text strings.Builder
	for {
		token, err := decoder.Token()
		if err != nil {
			return checkNode, err
		}

		switch t := token.(type) {
		case xml.CharData:
			text.Write(t)
		case xml.EndElement:
			if t.Name.Local == "check" {
				value := strings.TrimSpace(text.String())
				if checkNode.Type == "REGEX" && value == "" {
					return checkNode, fmt.Errorf("REGEX node value cannot be empty at line %d", elementLine)
				}
				if checkNode.Type == "PLUGIN" && value == "" {
					return checkNode, fmt.Errorf("PLUGIN node value cannot be empty at line %d", elementLine)
				}
				checkNode.Value = value
				if checkNode.Type == "PLUGIN" && checkNode.Value != "" {
					// Validate plugin call syntax
					pluginName, args, isNegated, err := ParseCheckNodePluginCall(checkNode.Value)
					if err != nil {
						return checkNode, fmt.Errorf("invalid plugin call syntax at line %d: %v", elementLine, err)
					}

					// Check if plugin exists
					pluginInstance, ok := plugin.GetPlugin(pluginName)
					if !ok {
						if _, tempExists := plugin.GetPluginNew(pluginName); tempExists {
							return checkNode, fmt.Errorf("cannot reference temporary plugin '%s' at line %d, please save it first", pluginName, elementLine)
						}
						return checkNode, fmt.Errorf("plugin not found: %s at line %d", pluginName, elementLine)
					}

					// Store parsed plugin info with negation flag
					// Use the original plugin instance to ensure statistics are recorded correctly
					checkNode.Plugin = pluginInstance
					// Store negation flag separately since we can't modify the original plugin
					checkNode.IsNegated = isNegated
					checkNode.PluginArgs = args
				}

				// Validate logic and delimiter combination
				if checkNode.Logic != "" && checkNode.Delimiter == "" {
					return checkNode, fmt.Errorf("delimiter cannot be empty when logic is specified at line %d", elementLine)
				}
				if checkNode.Logic == "" && checkNode.Delimiter != "" {
					return checkNode, fmt.Errorf("logic cannot be empty when delimiter is specified at line %d", elementLine)
				}
				if checkNode.Type == "REGEX" {
					if err := checkNode.compileRegexValues(); err != nil {
						return checkNode, fmt.Errorf("%w at line %d", err, elementLine)
					}
				}

				return checkNode, nil
			}
		}
	}
}

func parseThreshold(element xml.StartElement, decoder *XMLDecoder, elementLine int) (Threshold, error) {
	threshold := Threshold{source: decoder.current}

	// Parse attributes with validation
	for _, attr := range element.Attr {
		switch attr.Name.Local {
		case "id":
			threshold.ID = strings.TrimSpace(attr.Value)
		case "group_by":
			group_by := strings.TrimSpace(attr.Value)
			if !hasGroupField(group_by) {
				return threshold, fmt.Errorf("threshold group_by cannot be empty at line %d", elementLine)
			}
			threshold.group_by = group_by
		case "range":
			rangeValue := strings.TrimSpace(attr.Value)
			if rangeValue == "" {
				return threshold, fmt.Errorf("threshold range cannot be empty at line %d", elementLine)
			}
			threshold.Range = rangeValue
		case "value":
			// Old syntax support - value as attribute
			if val, err := strconv.Atoi(attr.Value); err != nil {
				return threshold, fmt.Errorf("threshold value must be a positive integer, got '%s' at line %d", attr.Value, elementLine)
			} else if val <= 0 {
				return threshold, fmt.Errorf("threshold value must be greater than 0, got %d at line %d", val, elementLine)
			} else {
				threshold.Value = val
			}
		case "count_type":
			countType := strings.TrimSpace(attr.Value)
			if countType != "" && countType != "SUM" && countType != "CLASSIFY" {
				return threshold, fmt.Errorf("threshold count_type must be empty (default count mode), 'SUM', or 'CLASSIFY', got '%s' at line %d", countType, elementLine)
			}
			threshold.CountType = countType
		case "count_field":
			threshold.CountField = strings.TrimSpace(attr.Value)
		case "local_cache":
			localCache := strings.TrimSpace(attr.Value)
			if localCache != "" && localCache != "true" && localCache != "false" {
				return threshold, fmt.Errorf("threshold local_cache must be 'true' or 'false', got '%s' at line %d", localCache, elementLine)
			}
			threshold.LocalCache = localCache == "true"
		}
	}

	// Validate required attributes early
	if threshold.group_by == "" {
		return threshold, fmt.Errorf("threshold group_by is required at line %d", elementLine)
	}

	var text strings.Builder
	for {
		token, err := decoder.Token()
		if err != nil {
			return threshold, err
		}

		switch t := token.(type) {
		case xml.CharData:
			text.Write(t)
		case xml.EndElement:
			if t.Name.Local == "threshold" {
				content := strings.TrimSpace(text.String())
				if content != "" {
					if val, err := strconv.Atoi(content); err != nil {
						return threshold, fmt.Errorf("threshold value must be a positive integer, got '%s' at line %d", content, elementLine)
					} else if val <= 0 {
						return threshold, fmt.Errorf("threshold value must be greater than 0, got %d at line %d", val, elementLine)
					} else {
						threshold.Value = val
					}
				}
				// Additional validation
				if threshold.Range == "" {
					return threshold, fmt.Errorf("threshold range is required at line %d", elementLine)
				}
				if threshold.Value <= 0 {
					return threshold, fmt.Errorf("threshold value is required and must be positive at line %d", elementLine)
				}

				// Validate count_field requirement
				if (threshold.CountType == "SUM" || threshold.CountType == "CLASSIFY") && threshold.CountField == "" {
					return threshold, fmt.Errorf("threshold count_field cannot be empty when count_type is '%s' at line %d", threshold.CountType, elementLine)
				}

				return threshold, nil
			}
		}
	}
}

func parseAppend(element xml.StartElement, decoder *XMLDecoder, elementLine int) (Append, error) {
	appendElem := Append{source: decoder.current}

	// Parse attributes with validation
	for _, attr := range element.Attr {
		switch attr.Name.Local {
		case "type":
			appendType := strings.TrimSpace(attr.Value)
			if appendType != "" && appendType != "PLUGIN" {
				return appendElem, fmt.Errorf("append type must be empty or 'PLUGIN', got '%s' at line %d", appendType, elementLine)
			}
			appendElem.Type = appendType
		case "field":
			field := strings.TrimSpace(attr.Value)
			if field == "" {
				return appendElem, fmt.Errorf("append field cannot be empty at line %d", elementLine)
			}
			appendElem.FieldName = field
		}
	}

	// Parse content
	var text strings.Builder
	for {
		token, err := decoder.Token()
		if err != nil {
			return appendElem, err
		}

		switch t := token.(type) {
		case xml.CharData:
			text.Write(t)
		case xml.EndElement:
			if t.Name.Local == "append" {
				value := strings.TrimSpace(text.String())
				if appendElem.Type == "PLUGIN" && value == "" {
					return appendElem, fmt.Errorf("append plugin value cannot be empty at line %d", elementLine)
				}
				appendElem.Value = value
				// Additional validation
				if appendElem.FieldName == "" {
					return appendElem, fmt.Errorf("append field is required at line %d", elementLine)
				}

				if appendElem.Type == "PLUGIN" && appendElem.Value != "" {
					// Validate plugin call syntax
					pluginName, args, err := ParseFunctionCall(appendElem.Value)
					if err != nil {
						return appendElem, fmt.Errorf("invalid plugin call syntax at line %d: %v", elementLine, err)
					}

					// Check if plugin exists
					pluginInstance, ok := plugin.GetPlugin(pluginName)
					if !ok {
						if _, tempExists := plugin.GetPluginNew(pluginName); tempExists {
							return appendElem, fmt.Errorf("cannot reference temporary plugin '%s' at line %d, please save it first", pluginName, elementLine)
						}
						return appendElem, fmt.Errorf("plugin not found: %s at line %d", pluginName, elementLine)
					}

					// Store parsed plugin info
					appendElem.Plugin = pluginInstance
					appendElem.PluginArgs = args
				}

				return appendElem, nil
			}
		}
	}
}

func parseModify(element xml.StartElement, decoder *XMLDecoder, elementLine int) (Modify, error) {
	modifyElem := Modify{source: decoder.current}

	// Parse attributes: field is optional
	for _, attr := range element.Attr {
		switch attr.Name.Local {
		case "type":
			mtype := strings.TrimSpace(attr.Value)
			if mtype != "" && mtype != "PLUGIN" {
				return modifyElem, fmt.Errorf("modify type must be empty or 'PLUGIN', got '%s' at line %d", mtype, elementLine)
			}
			modifyElem.Type = mtype
		case "field":
			modifyElem.FieldName = strings.TrimSpace(attr.Value)
		}
	}

	// Parse content
	var text strings.Builder
	for {
		token, err := decoder.Token()
		if err != nil {
			return modifyElem, err
		}

		switch t := token.(type) {
		case xml.CharData:
			text.Write(t)
		case xml.EndElement:
			if t.Name.Local == "modify" {
				value := strings.TrimSpace(text.String())
				modifyElem.Value = value
				// If type is PLUGIN, validate plugin call
				if modifyElem.Type == "PLUGIN" {
					if strings.TrimSpace(modifyElem.Value) == "" {
						return modifyElem, fmt.Errorf("modify value (plugin call) cannot be empty at line %d", elementLine)
					}
					pluginName, args, err := ParseFunctionCall(modifyElem.Value)
					if err != nil {
						return modifyElem, fmt.Errorf("invalid plugin call syntax at line %d: %v", elementLine, err)
					}
					pluginInstance, ok := plugin.GetPlugin(pluginName)
					if !ok {
						if _, tempExists := plugin.GetPluginNew(pluginName); tempExists {
							return modifyElem, fmt.Errorf("cannot reference temporary plugin '%s' at line %d, please save it first", pluginName, elementLine)
						}
						return modifyElem, fmt.Errorf("plugin not found: %s at line %d", pluginName, elementLine)
					}
					modifyElem.Plugin = pluginInstance
					modifyElem.PluginArgs = args
				} else {
					// Literal mode: field must not be empty
					if strings.TrimSpace(modifyElem.FieldName) == "" {
						return modifyElem, fmt.Errorf("modify field cannot be empty when type is empty at line %d", elementLine)
					}
					// Value may be empty string; no plugin validation
				}

				return modifyElem, nil
			}
		}
	}
}

func parseMask(element xml.StartElement, decoder *XMLDecoder, elementLine int) (Mask, error) {
	var mask Mask
	var field string
	seen := make(map[string]bool, 2)
	for _, attr := range element.Attr {
		name := attr.Name.Local
		if seen[name] {
			return mask, fmt.Errorf("duplicate mask attribute %q at line %d", name, elementLine)
		}
		seen[name] = true
		switch name {
		case "field":
			field = strings.TrimSpace(attr.Value)
		case "pattern":
			if strings.TrimSpace(attr.Value) == "" {
				return mask, fmt.Errorf("mask pattern cannot be empty at line %d", elementLine)
			}
			pattern, err := rure.Compile(attr.Value)
			if err != nil {
				return mask, fmt.Errorf("invalid mask pattern at line %d: %w", elementLine, err)
			}
			mask.Pattern = pattern
		default:
			return mask, fmt.Errorf("unknown mask attribute %q at line %d", name, elementLine)
		}
	}
	if field == "" {
		return mask, fmt.Errorf("mask field is required at line %d", elementLine)
	}
	mask.FieldPath = common.StringToList(field)
	if slices.Contains(mask.FieldPath, "") || (strings.HasSuffix(field, ".") && !strings.HasSuffix(field, `\.`)) {
		return mask, fmt.Errorf("invalid mask field path %q at line %d", field, elementLine)
	}

	var replacement strings.Builder
	for {
		token, err := decoder.Token()
		if err != nil {
			return mask, err
		}
		switch t := token.(type) {
		case xml.CharData:
			replacement.Write(t)
		case xml.StartElement:
			return mask, fmt.Errorf("<mask> only accepts replacement text at line %d", decoder.line)
		case xml.EndElement:
			mask.Replacement = strings.TrimSpace(replacement.String())
			if mask.Replacement == "" {
				mask.Replacement = defaultMaskReplacement
			}
			return mask, nil
		}
	}
}

func parsePlugin(element xml.StartElement, decoder *XMLDecoder, elementLine int) (Plugin, error) {
	pluginElem := Plugin{source: decoder.current}

	// Parse content
	var text strings.Builder
	for {
		token, err := decoder.Token()
		if err != nil {
			return pluginElem, err
		}

		switch t := token.(type) {
		case xml.CharData:
			text.Write(t)
		case xml.EndElement:
			if t.Name.Local == "plugin" {
				value := strings.TrimSpace(text.String())
				if value == "" {
					return pluginElem, fmt.Errorf("plugin value cannot be empty at line %d", elementLine)
				}
				pluginElem.Value = value
				// Validate plugin call syntax
				pluginName, args, err := ParseFunctionCall(pluginElem.Value)
				if err != nil {
					return pluginElem, fmt.Errorf("invalid plugin call syntax at line %d: %v", elementLine, err)
				}

				// Check if plugin exists
				pluginInstance, ok := plugin.GetPlugin(pluginName)
				if !ok {
					if _, tempExists := plugin.GetPluginNew(pluginName); tempExists {
						return pluginElem, fmt.Errorf("cannot reference temporary plugin '%s' at line %d, please save it first", pluginName, elementLine)
					}
					return pluginElem, fmt.Errorf("plugin not found: %s at line %d", pluginName, elementLine)
				}

				// Store parsed plugin info
				pluginElem.Plugin = pluginInstance
				pluginElem.PluginArgs = args

				return pluginElem, nil
			}
		}
	}
}

func parseDel(element xml.StartElement, decoder *XMLDecoder, elementLine int) ([][]string, error) {
	var delFields [][]string

	// Parse content
	var text strings.Builder
	for {
		token, err := decoder.Token()
		if err != nil {
			return delFields, err
		}

		switch t := token.(type) {
		case xml.CharData:
			text.Write(t)
		case xml.EndElement:
			if t.Name.Local == "del" {
				content := strings.TrimSpace(text.String())
				if content == "" {
					return delFields, fmt.Errorf("del content cannot be empty at line %d", elementLine)
				}

				fields := strings.Split(content, ",")
				for _, field := range fields {
					field = strings.TrimSpace(field)
					if field != "" {
						fieldPath := common.StringToList(field)
						delFields = append(delFields, fieldPath)
					}
				}
				if len(delFields) == 0 {
					return delFields, fmt.Errorf("del must specify at least one field at line %d", elementLine)
				}
				return delFields, nil
			}
		}
	}
}

// Grouping ignores blank entries. A list made entirely of separators would
// turn a grouped threshold into a single counter for every tenant.
func hasGroupField(group string) bool {
	for field := range strings.SplitSeq(group, ",") {
		if strings.TrimSpace(field) != "" {
			return true
		}
	}
	return false
}
