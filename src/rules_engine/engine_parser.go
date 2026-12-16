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
	line    int
	parents []xml.Name
}

// NewXMLDecoder creates a new XMLDecoder
func NewXMLDecoder(r io.Reader) *XMLDecoder {
	return &XMLDecoder{
		Decoder: xml.NewDecoder(r),
		line:    1,
	}
}

// Token tracks line numbers and enforces mask placement, including inside operations that read their own XML.
func (d *XMLDecoder) Token() (xml.Token, error) {
	token, err := d.Decoder.Token()
	if err != nil {
		return token, err
	}

	// Count newlines in character data to track line numbers
	switch t := token.(type) {
	case xml.CharData:
		d.line += strings.Count(string(t), "\n")
	case xml.StartElement:
		if t.Name.Local == "mask" && (len(d.parents) == 0 || d.parents[len(d.parents)-1].Local != "rule") {
			return nil, fmt.Errorf("<mask> must be a direct child of <rule> at line %d", d.line)
		}
		d.parents = append(d.parents, t.Name)
	case xml.EndElement:
		d.parents = d.parents[:len(d.parents)-1]
	}

	return token, nil
}

// Skip uses Token so skipped XML still obeys placement checks and line tracking.
func (d *XMLDecoder) Skip() error {
	depth := len(d.parents)
	for len(d.parents) >= depth {
		if _, err := d.Token(); err != nil {
			return err
		}
	}
	return nil
}

func ParseRuleset(rawRuleset []byte) (*Ruleset, error) {
	// Create a custom decoder that tracks line numbers
	content := string(rawRuleset)
	decoder := NewXMLDecoder(strings.NewReader(content))

	var ruleset Ruleset
	var currentRule *Rule
	var currentChecklist *Checklist
	var inChecklist bool
	var operatorIDCounter int
	var currentLine int = 1

	for {
		// Track current line before getting token
		currentLine, _ = decoder.InputPos()

		token, err := decoder.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("error parsing XML at line %d: %v", currentLine, err)
		}

		switch element := token.(type) {
		case xml.StartElement:
			// Store line number for this element
			elementLine := currentLine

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
				if currentRule != nil {
					inChecklist = true
					currentChecklist = &Checklist{
						sourceLine: elementLine,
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
					// A referenced single-check iterator supplies one ANY/ALL
					// result to its parent, not a second mandatory rule step.
					if currentChecklist != nil && currentChecklist.bindIterator(iterator, operatorIDCounter) {
						continue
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
					if err := currentRule.bindRuleThresholds(); err != nil {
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

	ruleset.RulesCount = len(ruleset.Rules)
	// Initialize ruleset status to stopped
	ruleset.Status = common.StatusStopped
	return &ruleset, nil
}

// Resolve sibling thresholds after the whole rule is parsed so declaration
// order does not matter. Local IDs take precedence over rule-level IDs.
func (rule *Rule) bindRuleThresholds() error {
	if len(rule.ThresholdMap) == 0 || len(rule.ChecklistMap) == 0 {
		return nil
	}
	refs := make(map[string][]int)
	for op, cl := range rule.ChecklistMap {
		if cl.ConditionAST == nil {
			continue
		}
		local, err := cl.conditionIDs()
		if err != nil {
			return fmt.Errorf("rule %q, line %d: %w", rule.ID, cl.sourceLine, err)
		}
		for id := range cl.ConditionAST.AllLiteral {
			if !local[id] {
				refs[id] = append(refs[id], op)
			}
		}
	}
	// A bound threshold is evaluated by its checklist, never again as
	// a mandatory standalone step. Keep all other operations in order.
	for _, op := range *rule.Queue {
		if op.Type != T_Threshold {
			continue
		}
		th := rule.ThresholdMap[op.ID]
		targets, referenced := refs[th.ID]
		if !referenced {
			continue
		}
		if len(targets) == 0 {
			return fmt.Errorf("rule %q: ambiguous threshold ID %q", rule.ID, th.ID)
		}
		th.shared = len(targets) > 1
		rule.hasSharedThresholds = rule.hasSharedThresholds || th.shared
		for _, target := range targets {
			cl := rule.ChecklistMap[target]
			cl.ThresholdNodes = append(cl.ThresholdNodes, th)
			rule.ChecklistMap[target] = cl
		}
		refs[th.ID] = nil
		delete(rule.ThresholdMap, op.ID)
	}
	*rule.Queue = slices.DeleteFunc(*rule.Queue, func(op EngineOperator) bool {
		_, keep := rule.ThresholdMap[op.ID]
		return op.Type == T_Threshold && !keep
	})
	return nil
}

func parseIterator(element xml.StartElement, decoder *XMLDecoder, elementLine int) (Iterator, error) {
	var iterator Iterator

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
			return iterator, fmt.Errorf("error parsing iterator content at line %d: %v", elementLine, err)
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
				// Skip unknown elements
				if err := decoder.Skip(); err != nil {
					return iterator, fmt.Errorf("error skipping unknown element '%s' in iterator at line %d: %v", t.Name.Local, elementLine, err)
				}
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
	checklist := Checklist{sourceLine: elementLine}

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
			default:
				if err := decoder.Skip(); err != nil {
					return checklist, fmt.Errorf("error skipping unknown element '%s' in checklist at line %d: %v", t.Name.Local, elementLine, err)
				}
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
				seq.GroupBy = groupBy
			}
		case "local_cache":
			val := strings.TrimSpace(strings.ToLower(attr.Value))
			seq.LocalCache = (val == "true")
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
			return seq, fmt.Errorf("error parsing sequence content at line %d: %v", elementLine, err)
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
					return seq, fmt.Errorf("duplicate event id '%s' in sequence at line %d", eventDef.ID, decoder.line)
				}
				seq.Events[eventDef.ID] = &eventDef
				seq.EventOrder = append(seq.EventOrder, eventDef.ID)
			case "condition":
				// Parse <condition> text content
				var condBuf strings.Builder
				for {
					inner, err := decoder.Token()
					if err != nil {
						return seq, fmt.Errorf("error parsing condition content at line %d: %v", decoder.line, err)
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
					return seq, fmt.Errorf("sequence condition expression cannot be empty at line %d", decoder.line)
				}
				seq.ConditionExpr = condExpr
			default:
				if err := decoder.Skip(); err != nil {
					return seq, fmt.Errorf("error skipping unknown element '%s' in sequence at line %d: %v", t.Name.Local, decoder.line, err)
				}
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
	var eventDef EventDef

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
			return eventDef, fmt.Errorf("error parsing event content at line %d: %v", elementLine, err)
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
				if err := decoder.Skip(); err != nil {
					return eventDef, fmt.Errorf("error skipping unknown element '%s' in event at line %d: %v", t.Name.Local, decoder.line, err)
				}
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
	var checkNode CheckNodes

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
			field := strings.TrimSpace(attr.Value)
			// Check if field is empty and type is not PLUGIN (need to check checkNode.Type)
			if field == "" && checkNode.Type != "PLUGIN" {
				return checkNode, fmt.Errorf("check field cannot be empty at line %d", elementLine)
			}
			checkNode.Field = field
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

	for {
		token, err := decoder.Token()
		if err != nil {
			return checkNode, err
		}

		switch t := token.(type) {
		case xml.CharData:
			value := strings.TrimSpace(string(t))
			if checkNode.Type == "REGEX" && value == "" {
				return checkNode, fmt.Errorf("REGEX node value cannot be empty at line %d", elementLine)
			}
			if checkNode.Type == "PLUGIN" && value == "" {
				return checkNode, fmt.Errorf("PLUGIN node value cannot be empty at line %d", elementLine)
			}
			checkNode.Value = value
		case xml.EndElement:
			if t.Name.Local == "check" {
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
	var threshold Threshold

	// Parse attributes with validation
	for _, attr := range element.Attr {
		switch attr.Name.Local {
		case "id":
			threshold.ID = strings.TrimSpace(attr.Value)
		case "group_by":
			group_by := strings.TrimSpace(attr.Value)
			if group_by == "" {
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

	for {
		token, err := decoder.Token()
		if err != nil {
			return threshold, err
		}

		switch t := token.(type) {
		case xml.CharData:
			content := strings.TrimSpace(string(t))
			if content != "" {
				if val, err := strconv.Atoi(content); err != nil {
					return threshold, fmt.Errorf("threshold value must be a positive integer, got '%s' at line %d", content, elementLine)
				} else if val <= 0 {
					return threshold, fmt.Errorf("threshold value must be greater than 0, got %d at line %d", val, elementLine)
				} else {
					threshold.Value = val
				}
			}
		case xml.EndElement:
			if t.Name.Local == "threshold" {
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
	var appendElem Append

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
	for {
		token, err := decoder.Token()
		if err != nil {
			return appendElem, err
		}

		switch t := token.(type) {
		case xml.CharData:
			value := strings.TrimSpace(string(t))
			if appendElem.Type == "PLUGIN" && value == "" {
				return appendElem, fmt.Errorf("append plugin value cannot be empty at line %d", elementLine)
			}
			appendElem.Value = value
		case xml.EndElement:
			if t.Name.Local == "append" {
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
	var modifyElem Modify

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
	for {
		token, err := decoder.Token()
		if err != nil {
			return modifyElem, err
		}

		switch t := token.(type) {
		case xml.CharData:
			value := strings.TrimSpace(string(t))
			modifyElem.Value = value
		case xml.EndElement:
			if t.Name.Local == "modify" {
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
			return mask, fmt.Errorf("invalid mask content at line %d: %w", elementLine, err)
		}
		switch t := token.(type) {
		case xml.CharData:
			replacement.Write(t)
		case xml.StartElement:
			return mask, fmt.Errorf("<mask> only accepts replacement text at line %d", elementLine)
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
	var pluginElem Plugin

	// Parse content
	for {
		token, err := decoder.Token()
		if err != nil {
			return pluginElem, err
		}

		switch t := token.(type) {
		case xml.CharData:
			value := strings.TrimSpace(string(t))
			if value == "" {
				return pluginElem, fmt.Errorf("plugin value cannot be empty at line %d", elementLine)
			}
			pluginElem.Value = value
		case xml.EndElement:
			if t.Name.Local == "plugin" {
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
	for {
		token, err := decoder.Token()
		if err != nil {
			return delFields, err
		}

		switch t := token.(type) {
		case xml.CharData:
			content := strings.TrimSpace(string(t))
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
		case xml.EndElement:
			if t.Name.Local == "del" {
				if len(delFields) == 0 {
					return delFields, fmt.Errorf("del must specify at least one field at line %d", elementLine)
				}
				return delFields, nil
			}
		}
	}
}
