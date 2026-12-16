package rules_engine

import (
	"AgentSmith-HUB/common"
	"AgentSmith-HUB/logger"
	"AgentSmith-HUB/plugin"
	"encoding/xml"
	"errors"
	"fmt"
	"math"
	regexpgo "regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	regexp "github.com/BurntSushi/rure-go"
	"github.com/dgraph-io/ristretto/v2"
	"github.com/panjf2000/ants/v2"
)

// FromRawSymbol is the prefix indicating a value should be fetched from raw data.
const FromRawSymbol = "_$"
const SequenceCtxSymbol = "_@"
const PluginArgFromRawSymbol = "_$ORIDATA"
const FromRawSymbolLen = len(FromRawSymbol)
const SequenceCtxSymbolLen = len(SequenceCtxSymbol)

// Reserved variable prefixes and names in the rules engine
var reservedVariablePrefixes = []string{
	"_$",   // FromRawSymbol prefix
	"_@",   // SequenceCtxSymbol prefix
	"_hub", // Internal hub prefixes
	"#_",
}

var reservedVariableNames = []string{
	"_$ORIDATA", // PluginArgFromRawSymbol
}

// isValidVariableName validates if a variable name follows the naming rules:
// - Must start with a letter or underscore
// - Can contain letters, numbers, and underscores
// - Cannot start with reserved prefixes
// - Cannot be a reserved variable name
func isValidVariableName(name string) (bool, string) {
	if name == "" {
		return false, "variable name cannot be empty"
	}

	// Check if starts with letter or underscore
	if !((name[0] >= 'a' && name[0] <= 'z') || (name[0] >= 'A' && name[0] <= 'Z') || name[0] == '_') {
		return false, "variable name must start with a letter or underscore"
	}

	// Check reserved variable names first
	for _, reserved := range reservedVariableNames {
		if name == reserved {
			return false, fmt.Sprintf("variable name '%s' is reserved", name)
		}
	}

	// Check reserved prefixes
	for _, prefix := range reservedVariablePrefixes {
		if strings.HasPrefix(name, prefix) {
			return false, fmt.Sprintf("variable name cannot start with reserved prefix '%s'", prefix)
		}
	}

	// Check if contains only valid characters
	for i, r := range name {
		if !((r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_') {
			return false, fmt.Sprintf("variable name contains invalid character '%c' at position %d", r, i)
		}
	}

	return true, ""
}

// getMinPoolSize returns the minimum pool size
// Increased for better throughput on multi-core systems
func getMinPoolSize() int {
	cpuCount := runtime.NumCPU()
	minSize := cpuCount / 2 // Use half CPU cores as minimum (7 threads for 14-core system)
	if minSize < 4 {
		minSize = 4
	}
	return minSize
}

// getMaxPoolSize returns the maximum pool size based on CPU count
// Scales with CPU count for better resource utilization
func getMaxPoolSize() int {
	cpuCount := runtime.NumCPU()
	maxSize := cpuCount * 4 // 4 threads per CPU core (reduced from 8)
	if maxSize < 8 {
		maxSize = 8
	}
	return maxSize
}

var ConditionRegex = regexp.MustCompile("^([a-zA-Z0-9_-]+|\\(|\\)|\\s|not)+$")

type OperatorType int

const (
	T_CheckList OperatorType = iota // CheckList = 0
	T_Check                         // Check = 1
	T_Threshold                     // Threshold = 2
	T_Append                        // Append = 3
	T_Del                           // Del = 4
	T_Plugin                        // Plugin = 5
	T_Iterator                      // Iterator = 6
	T_Modify                        // Modify = 7
	T_Sequence                      // Sequence = 8 (CEP sequence detection)
	T_Mask
)

type EngineOperator struct {
	Type OperatorType
	ID   int
}

type Rule struct {
	ID   string `xml:"id,attr"`
	Name string `xml:"name,attr"`

	Queue *[]EngineOperator

	ChecklistMap map[int]Checklist
	CheckMap     map[int]CheckNodes
	ThresholdMap map[int]Threshold
	IteratorMap  map[int]Iterator
	AppendsMap   map[int]Append
	PluginMap    map[int]Plugin
	ModifyMap    map[int]Modify
	DelMap       map[int][][]string
	SequenceMap  map[int]Sequence
	MaskMap      map[int]Mask

	HitFields []string // Pre-collected field names relevant to this rule's matching logic

	// writeExtraCap sizes the root clone so this rule's top-level writes and
	// the hit markers fit without rehashing. Computed once at parse time.
	writeExtraCap       int
	hasSharedThresholds bool
}

type Ruleset struct {
	Status              common.Status
	StatusChangedAt     *time.Time `json:"status_changed_at,omitempty"`
	Err                 error      `json:"-"`
	Path                string
	XMLName             xml.Name
	Name                string
	Author              string
	RulesetID           string
	ProjectNodeSequence string
	Type                string

	IsDetection bool
	Rules       []Rule
	RulesCount  int

	UpStream     map[string]*chan map[string]interface{}
	DownStream   map[string]*chan map[string]interface{}
	downstreamMu sync.RWMutex

	work     common.PipelineWork
	stopChan chan struct{} // Control channel for Start/Stop
	antsPool *ants.Pool    // Ants thread pool

	Cache            *localThresholdCounter
	CacheForClassify *localClassifyCounter

	// CEP sequence state cache (local cache mode)
	SequenceCache *ristretto.Cache[string, *SequenceState]

	// Regex result cache for this ruleset instance
	RegexResultCache *RegexResultCache

	RawConfig string
	sampler   *common.Sampler

	// Performance optimization: pre-compute test mode flag
	isTestMode        bool
	testTasks         atomic.Int64
	testProcessed     atomic.Int64
	testPipeline      *common.TestPipeline
	isolatedTestState bool
	testThresholds    testThresholdState

	// metrics - only total count is needed now
	processTotal      uint64         // cumulative message processing total
	lastReportedTotal uint64         // For calculating increments in 10-second intervals
	wg                sync.WaitGroup // WaitGroup for goroutine management

	// CEP state manager for sequence partial match storage
	seqStateManager *CEPStateManager
	// Local value store for CEP event snapshots (enabled in local_cache mode)
	cepValueStore CEPValueStore

	// Collect runtime errors during test execution so API callers can surface them.
	runtimeErrorsMu sync.Mutex
	runtimeErrors   []string

	// Flag: true if any rule has a sequence with absence stages (needs absence scanner)
	hasAbsenceSequences bool

	// Fast lookup table for absence scanner: rule ID -> rule pointer
	ruleByID map[string]*Rule

	// OwnerProjects field removed - project usage is now calculated dynamically
}

type checklistIterator struct {
	id          string
	operationID int // key in the owning rule's IteratorMap
}

// Checklist contains the logical condition and nodes to check.
type Checklist struct {
	sourceLine     int
	iterators      []checklistIterator
	Condition      string       `xml:"condition,attr"`
	CheckNodes     []CheckNodes `xml:"node"`
	ThresholdNodes []Threshold  `xml:"threshold"` // Add support for threshold nodes
	ConditionAST   *ReCepAST
	ConditionFlag  bool
	ConditionMap   map[string]bool
}

func (r *Ruleset) downstreamSnapshot() []*chan map[string]interface{} {
	r.downstreamMu.RLock()
	defer r.downstreamMu.RUnlock()

	if len(r.DownStream) == 0 {
		return nil
	}

	downstreams := make([]*chan map[string]interface{}, 0, len(r.DownStream))
	for _, ch := range r.DownStream {
		if ch != nil {
			downstreams = append(downstreams, ch)
		}
	}

	return downstreams
}

func (r *Ruleset) CopyDownstream() map[string]*chan map[string]interface{} {
	r.downstreamMu.RLock()
	defer r.downstreamMu.RUnlock()

	return common.CloneMap(r.DownStream)
}

func (r *Ruleset) SetDownstream(downstreamID string, ch *chan map[string]interface{}) {
	r.downstreamMu.Lock()
	defer r.downstreamMu.Unlock()

	if r.DownStream == nil {
		r.DownStream = make(map[string]*chan map[string]interface{})
	}
	r.DownStream[downstreamID] = ch
}

func (r *Ruleset) DeleteDownstream(downstreamID string) {
	r.downstreamMu.Lock()
	defer r.downstreamMu.Unlock()

	delete(r.DownStream, downstreamID)
}

func (r *Ruleset) ResetDownstream() {
	r.downstreamMu.Lock()
	defer r.downstreamMu.Unlock()

	r.DownStream = make(map[string]*chan map[string]interface{})
}

func (r *Ruleset) sendToDownstream(msg map[string]interface{}) {
	for _, downCh := range r.downstreamSnapshot() {
		if !r.isolatedTestState {
			if !r.deliverBlocking(downCh, msg) {
				logger.Debug("Dropping message for a downstream channel that is already closed",
					"ruleset", r.RulesetID)
			}
			continue
		}
		if r.testPipeline != nil {
			r.testPipeline.Add()
		}
		if !r.deliverTestMessage(downCh, msg) {
			return
		}
	}
}

// deliverBlocking forwards one message and keeps the original blocking
// semantics. Project.cleanup() may close a downstream channel while this worker
// is still draining upstream. Recover per route so the worker can continue
// delivering the event to the remaining destinations.
func (r *Ruleset) deliverBlocking(downCh *chan map[string]interface{}, msg map[string]interface{}) (delivered bool) {
	defer func() {
		if recovered := recover(); recovered != nil {
			delivered = false
		}
	}()

	*downCh <- msg
	return true
}

// deliverTestMessage mirrors the test-mode send and reports whether the worker
// should keep forwarding to the remaining routes. A closed channel is treated
// the same way as a stop signal.
func (r *Ruleset) deliverTestMessage(downCh *chan map[string]interface{}, msg map[string]interface{}) (keepGoing bool) {
	defer func() {
		if recovered := recover(); recovered != nil {
			if r.testPipeline != nil {
				r.testPipeline.Done()
			}
			keepGoing = false
		}
	}()

	select {
	case *downCh <- msg:
		return true
	case <-r.stopChan:
		if r.testPipeline != nil {
			r.testPipeline.Done()
		}
		return false
	}
}

// SetTestPipeline attaches private accounting before a test ruleset starts.
func (r *Ruleset) SetTestPipeline(pipeline *common.TestPipeline) {
	r.testPipeline = pipeline
}

type Iterator struct {
	Type           string       `xml:"type,attr"` // ANY, ALL
	Field          string       `xml:"field,attr"`
	FieldList      []string     `xml:"field_list,attr"`
	Variable       string       `xml:"variable,attr"`
	CheckNodes     []CheckNodes `xml:"node"`
	ThresholdNodes []Threshold  `xml:"threshold"`
	Checklists     []Checklist  `xml:"checklist"`
}

// CheckNodes represents a single check operation in a checklist.
type CheckNodes struct {
	ruleID    string
	ID        string                              `xml:"id,attr"`
	Type      string                              `xml:"type,attr"`
	CheckFunc func(string, string) (bool, string) // function pointer for check logic
	Field     string                              `xml:"field,attr"`
	FieldList []string                            // parsed field path
	Logic     string                              `xml:"logic,attr"`
	Delimiter string                              `xml:"delimiter,attr"`

	DelimiterFieldList []string
	Value              string `xml:",chardata"`
	Regex              *regexp.Regex
	DelimiterRegex     map[string]*regexp.Regex
	regexMemoKey       string
	// valueMemoKey marks an equality OR-check whose candidate list is a
	// compile-time constant shared with at least one sibling check.
	valueMemoKey string
	// valueLowerSet holds the ASCII case-folded form of a large static equality
	// list. EQU/NCS_EQU compare with strings.EqualFold; when both sides are ASCII
	// that is exactly an ASCII case fold, so one lookup replaces a full scan.
	valueLowerSet map[string]struct{}

	Plugin     *plugin.Plugin
	PluginArgs []*PluginArg
	IsNegated  bool // Whether the plugin result should be negated (for ! prefix)
}

type PluginArg struct {
	//0 Value == RealValue
	//1 RealValue == GetCheckData(Value)
	//2 RealValue == ORI DATA
	Type int

	Value     interface{}
	RealValue interface{}

	// KeyList is Value split into path segments for a field reference (Type 1).
	// The rule's arguments are fixed after parsing, so the split is computed
	// once. It stays nil for arguments built at runtime; callers then fall back
	// to splitting Value on use.
	KeyList []string
}

// Threshold defines aggregation and counting logic for a rule.
// It supports grouping by fields, time-based ranges, and different counting methods.
type Threshold struct {
	shared         bool                // referenced by more than one checklist in this rule
	ID             string              `xml:"id,attr"` // ID for referencing in checklist conditions
	group_by       string              // Field to group by; populated by the custom parser
	GroupByList    map[string][]string // Parsed group by fields
	Range          string              `xml:"range,attr"` // Time range for aggregation
	RangeInt       int                 // Parsed range in seconds
	LocalCache     bool                `xml:"local_cache,attr"` // Whether to use local cache
	CountType      string              `xml:"count_type,attr"`  // Type of counting (SUM/CLASSIFY)
	CountField     string              `xml:"count_field,attr"` // Field to count
	CountFieldList []string            // Parsed count field path
	Value          int                 `xml:",chardata"` // Threshold value
	GroupByID      string              // Unique identifier for grouping
}

// Sequence defines a CEP sequence detection container.
// It holds event definitions, a condition expression, and configuration
// for temporal pattern matching across multiple events.
type Sequence struct {
	Within    string // Time window string (e.g., "5m", "1h")
	WithinMs  int64  // Parsed time window in milliseconds
	WithinSec int    // Parsed time window in seconds (for TTL)

	GroupBy     string   // Default correlation field(s), comma-separated
	GroupByList []string // Parsed default group_by fields
	// Pre-parsed field paths for GroupByList to avoid repeated StringToList on hot path
	GroupByFieldPaths [][]string

	LocalCache bool // true = use local Ristretto cache; false = use Redis

	Events     map[string]*EventDef // Event ID -> definition
	EventOrder []string             // Preserve definition order

	ConditionExpr string        // Raw condition expression string
	Condition     *CEPCondition // Parsed condition from cep_condition.go

	GroupByID string // Unique prefix for state keys: rulesetID + ruleID
}

// EventDef defines the matching criteria for a single event within a sequence.
type EventDef struct {
	ID        string // Unique identifier, referenced in condition expression
	EventTime string // Field name containing the event's timestamp (optional)
	// Pre-parsed event_time field path for faster timestamp extraction
	EventTimeFieldPath []string

	GroupBy     string   // Per-event correlation field(s) override
	GroupByList []string // Parsed per-event group_by fields
	// Pre-parsed field paths for GroupByList to avoid repeated StringToList on hot path
	GroupByFieldPaths [][]string

	CheckNodes []CheckNodes // Nested <check> elements
	Checklists []Checklist  // Nested <checklist> elements
	Thresholds []Threshold  // Nested <threshold> elements
	Appends    []Append     // Nested <append> elements (supports writing sequence context via "_@")
}

// Append defines additional fields to append after rule matching.
// It supports both static values and plugin-based dynamic values.
type Append struct {
	Type      string `xml:"type,attr"`  // Type of append (PLUGIN)
	FieldName string `xml:"field,attr"` // Name of field to append
	Value     string `xml:",chardata"`  // Value to append

	Plugin     *plugin.Plugin // Plugin instance if type is PLUGIN
	PluginArgs []*PluginArg   // Arguments for plugin execution
}

// Modify defines a modification operation to the data.
// - If FieldName is not empty: assign plugin result to the field
// - If FieldName is empty: replace the original data with the plugin result (must be a map)
type Modify struct {
	Type      string `xml:"type,attr"` // "" or "PLUGIN"
	FieldName string `xml:"field,attr"`
	Value     string `xml:",chardata"`

	Plugin     *plugin.Plugin
	PluginArgs []*PluginArg
}

// Mask replaces an existing field or the text matched by a compiled pattern.
type Mask struct {
	FieldPath   []string
	Pattern     *regexp.Regex
	Replacement string
}

// Plugin represents a plugin configuration with its execution parameters
type Plugin struct {
	Value      string         `xml:",chardata"` // Plugin value/configuration
	Plugin     *plugin.Plugin // Plugin instance
	PluginArgs []*PluginArg   // Arguments for plugin execution
}

// ValidationError represents a validation error with line number
type ValidationError struct {
	cause   error
	Line    int    `json:"line"`
	Message string `json:"message"`
	Detail  string `json:"detail,omitempty"`
}

// ValidationWarning represents a validation warning with line number
type ValidationWarning struct {
	Line    int    `json:"line"`
	Message string `json:"message"`
	Detail  string `json:"detail,omitempty"`
}

// ValidationResult represents the complete validation result
type ValidationResult struct {
	IsValid  bool                `json:"is_valid"`
	Errors   []ValidationError   `json:"errors"`
	Warnings []ValidationWarning `json:"warnings"`
}

// ValidateWithDetails performs detailed validation and returns structured errors with line numbers
func ValidateWithDetails(path string, raw string) (*ValidationResult, error) {
	// Use common file reading function
	rawRuleset, err := common.ReadContentFromPathOrRaw(path, raw)
	if err != nil {
		return nil, fmt.Errorf("failed to read ruleset configuration: %w", err)
	}

	result := &ValidationResult{
		IsValid:  true,
		Errors:   []ValidationError{},
		Warnings: []ValidationWarning{},
	}

	// Parse XML using new ParseRuleset function
	ruleset, err := ParseRuleset(rawRuleset)
	if err != nil {
		// Extract line number from error if possible
		lineNum := extractLineFromXMLError(err.Error())
		result.IsValid = false
		result.Errors = append(result.Errors, ValidationError{
			Line:    lineNum,
			Message: "XML parsing error",
			Detail:  err.Error(),
			cause:   fmt.Errorf("XML parsing error: %w", err),
		})
		return result, nil
	}

	// Perform detailed validation
	validateRulesetStructure(ruleset, string(rawRuleset), result)

	return result, nil
}

// extractLineFromXMLError extracts line number from XML parsing error message
func extractLineFromXMLError(errorMsg string) int {
	// Try to extract line number from XML error messages
	re := regexpgo.MustCompile(`line (\d+)`)
	matches := re.FindStringSubmatch(errorMsg)
	if len(matches) > 1 {
		if lineNum, err := strconv.Atoi(matches[1]); err == nil {
			return lineNum
		}
	}
	return 1
}

// extractLineFromEnhancedError extracts line number from enhanced error message
func extractLineFromEnhancedError(errorMsg string) int {
	// Try to extract line number from enhanced error messages like "at line 18"
	re := regexpgo.MustCompile(`at line (\d+)`)
	matches := re.FindStringSubmatch(errorMsg)
	if len(matches) > 1 {
		if lineNum, err := strconv.Atoi(matches[1]); err == nil {
			return lineNum
		}
	}

	// Try to extract line number from XML syntax error messages like "on line 18:"
	re2 := regexpgo.MustCompile(`on line (\d+):`)
	matches2 := re2.FindStringSubmatch(errorMsg)
	if len(matches2) > 1 {
		if lineNum, err := strconv.Atoi(matches2[1]); err == nil {
			return lineNum
		}
	}

	// Try to extract line number from our local_cache error messages like "at line 18)"
	re3 := regexpgo.MustCompile(`\(found .* at line (\d+)\)`)
	matches3 := re3.FindStringSubmatch(errorMsg)
	if len(matches3) > 1 {
		if lineNum, err := strconv.Atoi(matches3[1]); err == nil {
			return lineNum
		}
	}

	return 1
}

// getLineNumber finds the line number of a pattern in XML content
func getLineNumber(xmlContent, pattern string, occurrence int) int {
	lines := strings.Split(xmlContent, "\n")
	count := 0
	for i, line := range lines {
		if strings.Contains(line, pattern) {
			if count == occurrence {
				return i + 1
			}
			count++
		}
	}
	return 1
}

// findElementInRule finds the line number of an element within a specific rule
func findElementInRule(xmlContent, ruleID, pattern string, ruleIndex, elementIndex int) int {
	lines := strings.Split(xmlContent, "\n")
	var ruleStartLine, ruleEndLine int
	if ruleID != "" {
		for i, line := range lines {
			if strings.Contains(line, "<rule") && strings.Contains(line, fmt.Sprintf(`id="%s"`, ruleID)) {
				ruleStartLine = i + 1
				break
			}
		}
	}
	// Valid XML can use single quotes or split the start tag across lines.
	// Never index lines[-1] when the literal ID search misses.
	if ruleStartLine == 0 {
		ruleStartLine = getLineNumber(xmlContent, "<rule", ruleIndex)
	}

	// Find the end of current rule
	for i := ruleStartLine; i < len(lines); i++ {
		if strings.Contains(lines[i], "</rule>") {
			ruleEndLine = i + 1
			break
		}
	}
	if ruleEndLine == 0 {
		ruleEndLine = len(lines) // fallback to end of file
	}

	// Search for pattern within the rule boundaries
	patternCount := 0
	for i := ruleStartLine - 1; i < ruleEndLine; i++ {
		if strings.Contains(lines[i], pattern) {
			if patternCount == elementIndex {
				return i + 1
			}
			patternCount++
		}
	}

	return ruleStartLine
}

// findThresholdElementLine finds the exact line number of the threshold element
func findThresholdElementLine(xmlContent, ruleID string, ruleIndex int) int {
	return findElementInRule(xmlContent, ruleID, "<threshold", ruleIndex, 0)
}

// validateRulesetStructure performs detailed validation of ruleset structure
func validateRulesetStructure(ruleset *Ruleset, xmlContent string, result *ValidationResult) {
	// Validate root element type
	if ruleset.Type != "" && ruleset.Type != "DETECTION" && ruleset.Type != "EXCLUDE" {
		result.IsValid = false
		result.Errors = append(result.Errors, ValidationError{
			Line:    getLineNumber(xmlContent, "<root", 0),
			Message: "Root type must be 'DETECTION' or 'EXCLUDE'",
		})
	}

	// Check for duplicate rule IDs
	ruleIDMap := make(map[string]int)
	for i, rule := range ruleset.Rules {
		if rule.ID != "" {
			if prevIndex, exists := ruleIDMap[rule.ID]; exists {
				result.IsValid = false
				// Find the second occurrence of this rule ID
				lines := strings.Split(xmlContent, "\n")
				duplicateLine := 1
				ruleCount := 0
				for lineIndex, line := range lines {
					if strings.Contains(line, "<rule") && strings.Contains(line, fmt.Sprintf(`id="%s"`, rule.ID)) {
						ruleCount++
						if ruleCount == 2 { // Second occurrence
							duplicateLine = lineIndex + 1
							break
						}
					}
				}
				result.Errors = append(result.Errors, ValidationError{
					Line:    duplicateLine,
					Message: fmt.Sprintf("Duplicate rule ID: %s", rule.ID),
					Detail:  fmt.Sprintf("First occurrence at rule index %d", prevIndex),
				})
			} else {
				ruleIDMap[rule.ID] = i
			}
		}
	}

	// Validate each rule
	for ruleIndex, rule := range ruleset.Rules {
		validateRule(&rule, xmlContent, ruleIndex, result)
	}
}

// validateRule validates a single rule
func validateRule(rule *Rule, xmlContent string, ruleIndex int, result *ValidationResult) {
	ruleID := rule.ID
	var ruleLine int

	if ruleID != "" && strings.TrimSpace(ruleID) != "" {
		// Find rule line by ID - only match rule tags, not other elements
		lines := strings.Split(xmlContent, "\n")
		for i, line := range lines {
			if strings.Contains(line, "<rule") && strings.Contains(line, fmt.Sprintf(`id="%s"`, ruleID)) {
				ruleLine = i + 1
				break
			}
		}
		if ruleLine == 0 {
			ruleLine = getLineNumber(xmlContent, "<rule", ruleIndex)
		}
	} else {
		ruleLine = getLineNumber(xmlContent, "<rule", ruleIndex)
	}

	// Check required attributes
	if rule.ID == "" || strings.TrimSpace(rule.ID) == "" {
		result.IsValid = false
		result.Errors = append(result.Errors, ValidationError{
			Line:    ruleLine,
			Message: "Rule id cannot be empty",
		})
	}

	// Check for duplicate elements within this rule
	validateRuleDuplicateElements(xmlContent, ruleID, ruleIndex, result)

	// Validate standalone checks in CheckMap
	checkCount := 0
	for _, checkNode := range rule.CheckMap {
		validateStandaloneCheck(&checkNode, xmlContent, ruleID, ruleIndex, checkCount, result)
		checkCount++
	}

	// Validate checklists in ChecklistMap
	for _, checklist := range rule.ChecklistMap {
		validateChecklist(&checklist, xmlContent, ruleID, ruleIndex, result)
	}

	// Validate thresholds in ThresholdMap
	for _, threshold := range rule.ThresholdMap {
		validateThreshold(&threshold, xmlContent, ruleID, ruleIndex, result)
	}

	// Validate iterators in IteratorMap
	for _, iterator := range rule.IteratorMap {
		validateIterator(&iterator, xmlContent, ruleID, ruleIndex, result)
	}

	// Validate appends in AppendsMap
	appendCount := 0
	for _, appendElem := range rule.AppendsMap {
		validateAppend(&appendElem, xmlContent, ruleID, ruleIndex, appendCount, result)
		appendCount++
	}

	// Validate plugins in PluginMap
	pluginCount := 0
	for _, plugin := range rule.PluginMap {
		validatePlugin(&plugin, xmlContent, ruleID, ruleIndex, pluginCount, result)
		pluginCount++
	}

	// Validate modifies in ModifyMap
	modifyCount := 0
	for _, modify := range rule.ModifyMap {
		validateModify(&modify, xmlContent, ruleID, ruleIndex, modifyCount, result)
		modifyCount++
	}
}

// validateRuleDuplicateElements checks for duplicate elements within a rule
// Since all elements now support multiple instances, this function is kept for future validation needs
func validateRuleDuplicateElements(xmlContent, ruleID string, ruleIndex int, result *ValidationResult) {
	// All elements (check, del, append, checklist, plugin, threshold) now support multiple instances
	// No duplicate element validation is needed
	// This function is kept for potential future validation requirements
}

// validateStandaloneCheck validates standalone check elements
func validateStandaloneCheck(checkNode *CheckNodes, xmlContent, ruleID string, ruleIndex, checkIndex int, result *ValidationResult) {
	checkLine := findElementInRule(xmlContent, ruleID, "<check", ruleIndex, checkIndex)

	// Check required attributes
	if checkNode.Type == "" || strings.TrimSpace(checkNode.Type) == "" {
		result.IsValid = false
		result.Errors = append(result.Errors, ValidationError{
			Line:    checkLine,
			Message: "Check type cannot be empty",
			Detail:  fmt.Sprintf("Rule ID: %s", ruleID),
		})
	} else {
		// Validate check type against all supported types
		validTypes := []string{
			"PLUGIN", "END", "START", "NEND", "NSTART", "INCL", "NI",
			"NCS_END", "NCS_START", "NCS_NEND", "NCS_NSTART", "NCS_INCL", "NCS_NI",
			"MT", "LT", "REGEX", "ISNULL", "NOTNULL", "EQU", "NEQ", "NCS_EQU", "NCS_NEQ",
		}

		isValid := false
		for _, validType := range validTypes {
			if checkNode.Type == validType {
				isValid = true
				break
			}
		}

		if !isValid {
			result.IsValid = false
			result.Errors = append(result.Errors, ValidationError{
				Line:    checkLine,
				Message: "Check type must be one of: PLUGIN, END, START, NEND, NSTART, INCL, NI, NCS_END, NCS_START, NCS_NEND, NCS_NSTART, NCS_INCL, NCS_NI, MT, LT, REGEX, ISNULL, NOTNULL, EQU, NEQ, NCS_EQU, NCS_NEQ",
				Detail:  fmt.Sprintf("Rule ID: %s, Current value: '%s'", ruleID, checkNode.Type),
			})
		}
	}

	// For PLUGIN type nodes, field is optional since plugins can have their own parameters
	// For other node types, field is required
	if checkNode.Type != "PLUGIN" && (checkNode.Field == "" || strings.TrimSpace(checkNode.Field) == "") {
		result.IsValid = false
		result.Errors = append(result.Errors, ValidationError{
			Line:    checkLine,
			Message: "Check field cannot be empty for non-PLUGIN types",
			Detail:  fmt.Sprintf("Rule ID: %s", ruleID),
		})
	}

	// Validate plugin check
	if checkNode.Type == "PLUGIN" {
		nodeValue := strings.TrimSpace(checkNode.Value)
		if nodeValue == "" {
			result.IsValid = false
			result.Errors = append(result.Errors, ValidationError{
				Line:    checkLine,
				Message: "PLUGIN check value cannot be empty",
				Detail:  fmt.Sprintf("Rule ID: %s", ruleID),
			})
		} else {
			// Validate plugin parameters and return type for checknode
			validateCheckNodePluginCall(nodeValue, checkLine, ruleID, result)
		}
	}

	// Validate logic and delimiter combination
	if checkNode.Logic != "" && checkNode.Delimiter == "" {
		result.IsValid = false
		result.Errors = append(result.Errors, ValidationError{
			Line:    checkLine,
			Message: "Delimiter cannot be empty when logic is specified",
			Detail:  fmt.Sprintf("Rule ID: %s", ruleID),
		})
	}
	if checkNode.Logic == "" && checkNode.Delimiter != "" {
		result.IsValid = false
		result.Errors = append(result.Errors, ValidationError{
			Line:    checkLine,
			Message: "Logic cannot be empty when delimiter is specified",
			Detail:  fmt.Sprintf("Rule ID: %s", ruleID),
		})
	}
}

// validateChecklist validates checklist elements
func validateChecklist(checklist *Checklist, xmlContent, ruleID string, ruleIndex int, result *ValidationResult) {
	if checklist.nodeCount() == 0 {
		result.IsValid = false
		result.Errors = append(result.Errors, ValidationError{
			Line:    findElementInRule(xmlContent, ruleID, "<checklist", ruleIndex, 0),
			Message: "Checklist must have at least one check node or threshold node",
			Detail:  fmt.Sprintf("Rule ID: %s", ruleID),
		})
		return
	}

	// Check for duplicate node IDs
	nodeIDMap := make(map[string]int)
	hasCondition := checklist.Condition != "" && strings.TrimSpace(checklist.Condition) != ""

	// Validate check nodes
	for nodeIndex, node := range checklist.CheckNodes {
		nodeLine := findElementInRule(xmlContent, ruleID, "<check", ruleIndex, nodeIndex)

		// Check required attributes
		if node.Type == "" || strings.TrimSpace(node.Type) == "" {
			result.IsValid = false
			result.Errors = append(result.Errors, ValidationError{
				Line:    nodeLine,
				Message: "Check node type cannot be empty",
				Detail:  fmt.Sprintf("Rule ID: %s", ruleID),
			})
		} else {
			// Validate node type against all supported types
			validTypes := []string{
				"PLUGIN", "END", "START", "NEND", "NSTART", "INCL", "NI",
				"NCS_END", "NCS_START", "NCS_NEND", "NCS_NSTART", "NCS_INCL", "NCS_NI",
				"MT", "LT", "REGEX", "ISNULL", "NOTNULL", "EQU", "NEQ", "NCS_EQU", "NCS_NEQ",
			}

			isValid := false
			for _, validType := range validTypes {
				if node.Type == validType {
					isValid = true
					break
				}
			}

			if !isValid {
				result.IsValid = false
				result.Errors = append(result.Errors, ValidationError{
					Line:    nodeLine,
					Message: "Check node type must be one of: PLUGIN, END, START, NEND, NSTART, INCL, NI, NCS_END, NCS_START, NCS_NEND, NCS_NSTART, NCS_INCL, NCS_NI, MT, LT, REGEX, ISNULL, NOTNULL, EQU, NEQ, NCS_EQU, NCS_NEQ",
					Detail:  fmt.Sprintf("Rule ID: %s, Current value: '%s'", ruleID, node.Type),
				})
			}
		}

		// For PLUGIN type nodes, field is optional since plugins can have their own parameters
		// For other node types, field is required
		if node.Type != "PLUGIN" && (node.Field == "" || strings.TrimSpace(node.Field) == "") {
			result.IsValid = false
			result.Errors = append(result.Errors, ValidationError{
				Line:    nodeLine,
				Message: "Check node field cannot be empty",
				Detail:  fmt.Sprintf("Rule ID: %s", ruleID),
			})
		}

		// Check node ID if condition is present
		if hasCondition {
			if node.ID == "" || strings.TrimSpace(node.ID) == "" {
				result.IsValid = false
				result.Errors = append(result.Errors, ValidationError{
					Line:    nodeLine,
					Message: "Check node id cannot be empty when condition is used",
					Detail:  fmt.Sprintf("Rule ID: %s", ruleID),
				})
			} else if prevIndex, exists := nodeIDMap[node.ID]; exists {
				result.IsValid = false
				result.Errors = append(result.Errors, ValidationError{
					Line:    nodeLine,
					Message: fmt.Sprintf("Duplicate node ID: %s", node.ID),
					Detail:  fmt.Sprintf("Rule ID: %s, first occurrence at node index %d", ruleID, prevIndex),
				})
			} else {
				nodeIDMap[node.ID] = nodeIndex
			}
		}

		// Validate logic and delimiter consistency
		if node.Logic != "" && node.Delimiter == "" {
			result.IsValid = false
			result.Errors = append(result.Errors, ValidationError{
				Line:    nodeLine,
				Message: "Delimiter cannot be empty when logic is specified",
				Detail:  fmt.Sprintf("Rule ID: %s", ruleID),
			})
		}
		if node.Logic == "" && node.Delimiter != "" {
			result.IsValid = false
			result.Errors = append(result.Errors, ValidationError{
				Line:    nodeLine,
				Message: "Logic cannot be empty when delimiter is specified",
				Detail:  fmt.Sprintf("Rule ID: %s", ruleID),
			})
		}

		// Validate logic values
		if node.Logic != "" && node.Logic != "AND" && node.Logic != "OR" {
			result.IsValid = false
			result.Errors = append(result.Errors, ValidationError{
				Line:    nodeLine,
				Message: "Logic must be either 'AND' or 'OR'",
				Detail:  fmt.Sprintf("Rule ID: %s, Current value: '%s'", ruleID, node.Logic),
			})
		}
	}

	// Validate threshold nodes
	for thresholdIndex, threshold := range checklist.ThresholdNodes {
		thresholdLine := findElementInRule(xmlContent, ruleID, "<threshold", ruleIndex, thresholdIndex)

		// Validate threshold attributes
		if threshold.group_by == "" || strings.TrimSpace(threshold.group_by) == "" {
			result.IsValid = false
			result.Errors = append(result.Errors, ValidationError{
				Line:    thresholdLine,
				Message: "Threshold group_by cannot be empty",
				Detail:  fmt.Sprintf("Rule ID: %s", ruleID),
			})
		}

		if threshold.Range == "" || strings.TrimSpace(threshold.Range) == "" {
			result.IsValid = false
			result.Errors = append(result.Errors, ValidationError{
				Line:    thresholdLine,
				Message: "Threshold range cannot be empty",
				Detail:  fmt.Sprintf("Rule ID: %s", ruleID),
			})
		}

		if threshold.Value <= 0 {
			result.IsValid = false
			result.Errors = append(result.Errors, ValidationError{
				Line:    thresholdLine,
				Message: "Threshold value must be a positive integer (greater than 0)",
				Detail:  fmt.Sprintf("Rule ID: %s, Current value: %d", ruleID, threshold.Value),
			})
		}

		// Validate count_type
		if threshold.CountType != "" && threshold.CountType != "SUM" && threshold.CountType != "CLASSIFY" {
			result.IsValid = false
			result.Errors = append(result.Errors, ValidationError{
				Line:    thresholdLine,
				Message: "Threshold count_type must be empty (default count mode), 'SUM', or 'CLASSIFY'",
				Detail:  fmt.Sprintf("Rule ID: %s, Current value: '%s'", ruleID, threshold.CountType),
			})
		}

		// Validate count_field for SUM and CLASSIFY types
		if (threshold.CountType == "SUM" || threshold.CountType == "CLASSIFY") &&
			(threshold.CountField == "" || strings.TrimSpace(threshold.CountField) == "") {
			result.IsValid = false
			result.Errors = append(result.Errors, ValidationError{
				Line:    thresholdLine,
				Message: "Threshold count_field cannot be empty when count_type is 'SUM' or 'CLASSIFY'",
				Detail:  fmt.Sprintf("Rule ID: %s", ruleID),
			})
		}

		// Check threshold ID for condition checking
		if hasCondition {
			thresholdID := threshold.ID
			if thresholdID == "" {
				thresholdID = fmt.Sprintf("threshold_%d", thresholdIndex)
			}

			if prevIndex, exists := nodeIDMap[thresholdID]; exists {
				result.IsValid = false
				result.Errors = append(result.Errors, ValidationError{
					Line:    thresholdLine,
					Message: fmt.Sprintf("Duplicate threshold ID: %s", thresholdID),
					Detail:  fmt.Sprintf("Rule ID: %s, first occurrence at index %d", ruleID, prevIndex),
				})
			} else {
				nodeIDMap[thresholdID] = thresholdIndex
			}
		}
	}

	if err := checklist.validateConditionReferences(); err != nil {
		result.IsValid = false
		line := checklist.sourceLine
		cause := fmt.Errorf("%w (rule %q, line %d)", err, ruleID, line)
		result.Errors = append(result.Errors, ValidationError{
			Line:    line,
			Message: cause.Error(),
			Detail:  fmt.Sprintf("Rule ID: %s, Condition: %s", ruleID, checklist.Condition),
			cause:   cause,
		})
	}
}

// validateThreshold validates threshold elements
func validateThreshold(threshold *Threshold, xmlContent, ruleID string, ruleIndex int, result *ValidationResult) {
	if threshold.group_by == "" && threshold.Range == "" && threshold.Value == 0 {
		// No threshold defined, skip validation
		return
	}

	// Find the actual threshold element line with improved accuracy
	thresholdLine := findThresholdElementLine(xmlContent, ruleID, ruleIndex)

	if threshold.group_by == "" || strings.TrimSpace(threshold.group_by) == "" {
		result.IsValid = false
		result.Errors = append(result.Errors, ValidationError{
			Line:    thresholdLine,
			Message: "Threshold group_by cannot be empty",
			Detail:  fmt.Sprintf("Rule ID: %s", ruleID),
		})
	}

	if threshold.Range == "" || strings.TrimSpace(threshold.Range) == "" {
		result.IsValid = false
		result.Errors = append(result.Errors, ValidationError{
			Line:    thresholdLine,
			Message: "Threshold range cannot be empty",
			Detail:  fmt.Sprintf("Rule ID: %s", ruleID),
		})
	}

	// Enhanced validation for threshold value - must be a positive integer
	if threshold.Value <= 0 {
		result.IsValid = false
		result.Errors = append(result.Errors, ValidationError{
			Line:    thresholdLine,
			Message: "Threshold value must be a positive integer (greater than 0)",
			Detail:  fmt.Sprintf("Rule ID: %s, Current value: %d", ruleID, threshold.Value),
		})
	}

	// Validate count_type - must be empty (default count mode), "SUM", or "CLASSIFY"
	if threshold.CountType != "" && threshold.CountType != "SUM" && threshold.CountType != "CLASSIFY" {
		result.IsValid = false
		result.Errors = append(result.Errors, ValidationError{
			Line:    thresholdLine,
			Message: "Threshold count_type must be empty (default count mode), 'SUM', or 'CLASSIFY'",
			Detail:  fmt.Sprintf("Rule ID: %s, Current value: '%s'", ruleID, threshold.CountType),
		})
	}

	// Validate count_field - only required when count_type is "SUM" or "CLASSIFY"
	if threshold.CountType == "SUM" || threshold.CountType == "CLASSIFY" {
		if threshold.CountField == "" || strings.TrimSpace(threshold.CountField) == "" {
			result.IsValid = false
			result.Errors = append(result.Errors, ValidationError{
				Line:    thresholdLine,
				Message: "Threshold count_field cannot be empty when count_type is 'SUM' or 'CLASSIFY'",
				Detail:  fmt.Sprintf("Rule ID: %s, count_type: '%s'", ruleID, threshold.CountType),
			})
		}
	} else {
		// For default count mode (empty count_type), count_field should be empty or ignored
		if threshold.CountField != "" && strings.TrimSpace(threshold.CountField) != "" {
			result.Warnings = append(result.Warnings, ValidationWarning{
				Line:    thresholdLine,
				Message: "Threshold count_field is not needed for default count mode (count_type is empty)",
				Detail:  fmt.Sprintf("Rule ID: %s, count_field will be ignored", ruleID),
			})
		}
	}
}
func validateIterator(iterator *Iterator, xmlContent, ruleID string, ruleIndex int, result *ValidationResult) {
	iteratorLine := findElementInRule(xmlContent, ruleID, "<iterator", ruleIndex, 0)

	// Validate required fields
	if iterator.Type == "" || strings.TrimSpace(iterator.Type) == "" {
		result.IsValid = false
		result.Errors = append(result.Errors, ValidationError{
			Line:    iteratorLine,
			Message: "Iterator type cannot be empty",
			Detail:  fmt.Sprintf("Rule ID: %s", ruleID),
		})
	} else if iterator.Type != "ANY" && iterator.Type != "ALL" {
		result.IsValid = false
		result.Errors = append(result.Errors, ValidationError{
			Line:    iteratorLine,
			Message: "Iterator type must be 'ANY' or 'ALL'",
			Detail:  fmt.Sprintf("Rule ID: %s, got: %s", ruleID, iterator.Type),
		})
	}

	if iterator.Field == "" || strings.TrimSpace(iterator.Field) == "" {
		result.IsValid = false
		result.Errors = append(result.Errors, ValidationError{
			Line:    iteratorLine,
			Message: "Iterator field cannot be empty",
			Detail:  fmt.Sprintf("Rule ID: %s", ruleID),
		})
	}

	if iterator.Variable == "" || strings.TrimSpace(iterator.Variable) == "" {
		result.IsValid = false
		result.Errors = append(result.Errors, ValidationError{
			Line:    iteratorLine,
			Message: "Iterator variable cannot be empty",
			Detail:  fmt.Sprintf("Rule ID: %s", ruleID),
		})
	} else {
		// Validate variable name format
		if valid, errMsg := isValidVariableName(strings.TrimSpace(iterator.Variable)); !valid {
			result.IsValid = false
			result.Errors = append(result.Errors, ValidationError{
				Line:    iteratorLine,
				Message: fmt.Sprintf("Invalid iterator variable name '%s': %s", iterator.Variable, errMsg),
				Detail:  fmt.Sprintf("Rule ID: %s", ruleID),
			})
		}
	}

	// Validate that iterator has at least one check node or threshold node
	if len(iterator.CheckNodes) == 0 && len(iterator.ThresholdNodes) == 0 && len(iterator.Checklists) == 0 {
		result.IsValid = false
		result.Errors = append(result.Errors, ValidationError{
			Line:    iteratorLine,
			Message: "Iterator must have at least one check node or threshold node or checklist",
			Detail:  fmt.Sprintf("Rule ID: %s", ruleID),
		})
	}

	// Validate check nodes within iterator
	for i, checkNode := range iterator.CheckNodes {
		validateIteratorCheckNode(&checkNode, xmlContent, ruleID, ruleIndex, i, result)
	}

	// Validate threshold nodes within iterator
	for i, threshold := range iterator.ThresholdNodes {
		validateIteratorThreshold(&threshold, xmlContent, ruleID, ruleIndex, i, result)
	}

	// Validate checklists within iterator
	for _, cl := range iterator.Checklists {
		// Reuse checklist validation
		validateChecklist(&cl, xmlContent, ruleID, ruleIndex, result)
	}
}

// validateIteratorCheckNode validates check nodes within an iterator
func validateIteratorCheckNode(checkNode *CheckNodes, xmlContent, ruleID string, ruleIndex, checkIndex int, result *ValidationResult) {
	// Find the line number for this specific check node within the iterator
	checkLine := findElementInRule(xmlContent, ruleID, "<check", ruleIndex, checkIndex)

	// Validate required fields for check node
	if checkNode.Type == "" || strings.TrimSpace(checkNode.Type) == "" {
		result.IsValid = false
		result.Errors = append(result.Errors, ValidationError{
			Line:    checkLine,
			Message: "Iterator check node type cannot be empty",
			Detail:  fmt.Sprintf("Rule ID: %s", ruleID),
		})
	}

	// For non-PLUGIN types, field is required
	if checkNode.Type != "PLUGIN" && (checkNode.Field == "" || strings.TrimSpace(checkNode.Field) == "") {
		result.IsValid = false
		result.Errors = append(result.Errors, ValidationError{
			Line:    checkLine,
			Message: "Iterator check node field cannot be empty for non-PLUGIN types",
			Detail:  fmt.Sprintf("Rule ID: %s, Type: %s", ruleID, checkNode.Type),
		})
	}

	// Validate logic field if present
	if checkNode.Logic != "" && checkNode.Logic != "OR" && checkNode.Logic != "AND" {
		result.IsValid = false
		result.Errors = append(result.Errors, ValidationError{
			Line:    checkLine,
			Message: "Iterator check node logic must be 'OR' or 'AND'",
			Detail:  fmt.Sprintf("Rule ID: %s, got: %s", ruleID, checkNode.Logic),
		})
	}
}

// validateIteratorThreshold validates threshold nodes within an iterator
func validateIteratorThreshold(threshold *Threshold, xmlContent, ruleID string, ruleIndex, thresholdIndex int, result *ValidationResult) {
	// Find the line number for this specific threshold node within the iterator
	thresholdLine := findElementInRule(xmlContent, ruleID, "<threshold", ruleIndex, thresholdIndex)

	// Validate required fields for threshold
	if threshold.group_by == "" || strings.TrimSpace(threshold.group_by) == "" {
		result.IsValid = false
		result.Errors = append(result.Errors, ValidationError{
			Line:    thresholdLine,
			Message: "Iterator threshold group_by cannot be empty",
			Detail:  fmt.Sprintf("Rule ID: %s", ruleID),
		})
	}

	if threshold.Range == "" || strings.TrimSpace(threshold.Range) == "" {
		result.IsValid = false
		result.Errors = append(result.Errors, ValidationError{
			Line:    thresholdLine,
			Message: "Iterator threshold range cannot be empty",
			Detail:  fmt.Sprintf("Rule ID: %s", ruleID),
		})
	}

	if threshold.Value <= 0 {
		result.IsValid = false
		result.Errors = append(result.Errors, ValidationError{
			Line:    thresholdLine,
			Message: "Iterator threshold value must be a positive integer (greater than 0)",
			Detail:  fmt.Sprintf("Rule ID: %s, got: %d", ruleID, threshold.Value),
		})
	}

	// Validate count_type if present
	if threshold.CountType != "" && threshold.CountType != "SUM" && threshold.CountType != "CLASSIFY" {
		result.IsValid = false
		result.Errors = append(result.Errors, ValidationError{
			Line:    thresholdLine,
			Message: "Iterator threshold count_type must be empty (default count mode), 'SUM', or 'CLASSIFY'",
			Detail:  fmt.Sprintf("Rule ID: %s, got: %s", ruleID, threshold.CountType),
		})
	}

	// Validate count_field for SUM and CLASSIFY types
	if (threshold.CountType == "SUM" || threshold.CountType == "CLASSIFY") &&
		(threshold.CountField == "" || strings.TrimSpace(threshold.CountField) == "") {
		result.IsValid = false
		result.Errors = append(result.Errors, ValidationError{
			Line:    thresholdLine,
			Message: "Iterator threshold count_field cannot be empty when count_type is 'SUM' or 'CLASSIFY'",
			Detail:  fmt.Sprintf("Rule ID: %s, count_type: %s", ruleID, threshold.CountType),
		})
	}
}

// validateAppend validates append elements
func validateAppend(appendElem *Append, xmlContent, ruleID string, ruleIndex, appendIndex int, result *ValidationResult) {
	appendLine := findElementInRule(xmlContent, ruleID, "<append", ruleIndex, appendIndex)

	if appendElem.FieldName == "" || strings.TrimSpace(appendElem.FieldName) == "" {
		result.IsValid = false
		result.Errors = append(result.Errors, ValidationError{
			Line:    appendLine,
			Message: "Append field cannot be empty",
			Detail:  fmt.Sprintf("Rule ID: %s", ruleID),
		})
	}

	if appendElem.Type == "PLUGIN" {
		value := strings.TrimSpace(appendElem.Value)
		if value == "" {
			result.IsValid = false
			result.Errors = append(result.Errors, ValidationError{
				Line:    appendLine,
				Message: "Append plugin value cannot be empty",
				Detail:  fmt.Sprintf("Rule ID: %s", ruleID),
			})
		} else {
			// For append elements, we support both check-type (bool) and interface{} type plugins
			// Parse the plugin function call
			pluginName, args, err := ParseFunctionCall(value)
			if err != nil {
				result.IsValid = false
				result.Errors = append(result.Errors, ValidationError{
					Line:    appendLine,
					Message: "Invalid plugin call syntax",
					Detail:  fmt.Sprintf("Rule ID: %s, Error: %s", ruleID, err.Error()),
				})
				return
			}

			// Check if plugin exists
			var pluginInstance *plugin.Plugin
			if p, ok := plugin.GetPlugin(pluginName); ok {
				pluginInstance = p
			} else {
				// Check if it's a temporary component
				if _, tempExists := plugin.GetPluginNew(pluginName); tempExists {
					result.IsValid = false
					result.Errors = append(result.Errors, ValidationError{
						Line:    appendLine,
						Message: "Cannot reference temporary plugin, please save it first",
						Detail:  fmt.Sprintf("Rule ID: %s, Plugin: %s", ruleID, pluginName),
					})
					return
				} else {
					result.IsValid = false
					result.Errors = append(result.Errors, ValidationError{
						Line:    appendLine,
						Message: "Plugin not found",
						Detail:  fmt.Sprintf("Rule ID: %s, Plugin: %s", ruleID, pluginName),
					})
					return
				}
			}

			// Validate plugin parameters
			validatePluginParameters(pluginInstance, args, value, appendLine, ruleID, result)

			// Add info about supported plugin types for user awareness
			if pluginInstance.ReturnType == "bool" {
				result.Warnings = append(result.Warnings, ValidationWarning{
					Line:    appendLine,
					Message: fmt.Sprintf("Plugin '%s' returns bool type", pluginName),
					Detail:  fmt.Sprintf("Rule ID: %s, Bool value (true/false) will be appended to field '%s'", ruleID, appendElem.FieldName),
				})
			} else if pluginInstance.ReturnType == "interface{}" {
				result.Warnings = append(result.Warnings, ValidationWarning{
					Line:    appendLine,
					Message: fmt.Sprintf("Plugin '%s' returns interface{} type", pluginName),
					Detail:  fmt.Sprintf("Rule ID: %s, Plugin result will be appended to field '%s'", ruleID, appendElem.FieldName),
				})
			}
		}
	}
}

// validateModify validates modify elements
func validateModify(modifyElem *Modify, xmlContent, ruleID string, ruleIndex, modifyIndex int, result *ValidationResult) {
	modifyLine := findElementInRule(xmlContent, ruleID, "<modify", ruleIndex, modifyIndex)

	mtype := strings.TrimSpace(modifyElem.Type)
	if mtype != "" && mtype != "PLUGIN" {
		result.IsValid = false
		result.Errors = append(result.Errors, ValidationError{
			Line:    modifyLine,
			Message: "Modify type must be empty or 'PLUGIN'",
			Detail:  fmt.Sprintf("Rule ID: %s, Current value: '%s'", ruleID, mtype),
		})
		return
	}

	if mtype == "" {
		// Literal mode: field is required
		if strings.TrimSpace(modifyElem.FieldName) == "" {
			result.IsValid = false
			result.Errors = append(result.Errors, ValidationError{
				Line:    modifyLine,
				Message: "Modify field cannot be empty when type is empty",
				Detail:  fmt.Sprintf("Rule ID: %s", ruleID),
			})
		}
		// Value can be empty string literal; no further checks
		return
	}

	// PLUGIN mode
	value := strings.TrimSpace(modifyElem.Value)
	if value == "" {
		result.IsValid = false
		result.Errors = append(result.Errors, ValidationError{
			Line:    modifyLine,
			Message: "Modify value (plugin call) cannot be empty when type is 'PLUGIN'",
			Detail:  fmt.Sprintf("Rule ID: %s", ruleID),
		})
		return
	}

	// Parse the plugin function call
	pluginName, args, err := ParseFunctionCall(value)
	if err != nil {
		result.IsValid = false
		result.Errors = append(result.Errors, ValidationError{
			Line:    modifyLine,
			Message: "Invalid plugin call syntax",
			Detail:  fmt.Sprintf("Rule ID: %s, Error: %s", ruleID, err.Error()),
		})
		return
	}

	// Check if plugin exists
	var pluginInstance *plugin.Plugin
	if p, ok := plugin.GetPlugin(pluginName); ok {
		pluginInstance = p
	} else {
		if _, tempExists := plugin.GetPluginNew(pluginName); tempExists {
			result.IsValid = false
			result.Errors = append(result.Errors, ValidationError{
				Line:    modifyLine,
				Message: "Cannot reference temporary plugin, please save it first",
				Detail:  fmt.Sprintf("Rule ID: %s, Plugin: %s", ruleID, pluginName),
			})
			return
		} else {
			result.IsValid = false
			result.Errors = append(result.Errors, ValidationError{
				Line:    modifyLine,
				Message: "Plugin not found",
				Detail:  fmt.Sprintf("Rule ID: %s, Plugin: %s", ruleID, pluginName),
			})
			return
		}
	}

	// Validate plugin parameters
	validatePluginParameters(pluginInstance, args, value, modifyLine, ruleID, result)

	if pluginInstance.ReturnType == "bool" {
		result.Warnings = append(result.Warnings, ValidationWarning{
			Line:    modifyLine,
			Message: "Plugin returns bool; replacing entire data requires map result",
			Detail:  fmt.Sprintf("Rule ID: %s, Field empty will be ignored for bool result", ruleID),
		})
	}
}

// validatePlugin validates plugin elements
func validatePlugin(pluginElem *Plugin, xmlContent, ruleID string, ruleIndex, pluginIndex int, result *ValidationResult) {
	pluginLine := findElementInRule(xmlContent, ruleID, "<plugin", ruleIndex, pluginIndex)

	value := strings.TrimSpace(pluginElem.Value)
	if value == "" {
		result.IsValid = false
		result.Errors = append(result.Errors, ValidationError{
			Line:    pluginLine,
			Message: "Plugin value cannot be empty",
			Detail:  fmt.Sprintf("Rule ID: %s", ruleID),
		})
	} else {
		// For plugin elements, we support any type of plugins (both bool and interface{} return types)
		// Parse the plugin function call
		pluginName, args, err := ParseFunctionCall(value)
		if err != nil {
			result.IsValid = false
			result.Errors = append(result.Errors, ValidationError{
				Line:    pluginLine,
				Message: "Invalid plugin call syntax",
				Detail:  fmt.Sprintf("Rule ID: %s, Error: %s", ruleID, err.Error()),
			})
			return
		}

		// Check if plugin exists (using fully qualified names to avoid conflict with parameter name)
		var pluginInstance *plugin.Plugin
		if p, ok := plugin.GetPlugin(pluginName); ok {
			pluginInstance = p
		} else {
			// Check if it's a temporary component
			if _, tempExists := plugin.GetPluginNew(pluginName); tempExists {
				result.IsValid = false
				result.Errors = append(result.Errors, ValidationError{
					Line:    pluginLine,
					Message: "Cannot reference temporary plugin, please save it first",
					Detail:  fmt.Sprintf("Rule ID: %s, Plugin: %s", ruleID, pluginName),
				})
				return
			} else {
				result.IsValid = false
				result.Errors = append(result.Errors, ValidationError{
					Line:    pluginLine,
					Message: "Plugin not found",
					Detail:  fmt.Sprintf("Rule ID: %s, Plugin: %s", ruleID, pluginName),
				})
				return
			}
		}

		// Validate plugin parameters
		validatePluginParameters(pluginInstance, args, value, pluginLine, ruleID, result)

		// Add info about supported plugin types for user awareness
		if pluginInstance.ReturnType == "bool" {
			result.Warnings = append(result.Warnings, ValidationWarning{
				Line:    pluginLine,
				Message: fmt.Sprintf("Plugin '%s' returns bool type", pluginName),
				Detail:  fmt.Sprintf("Rule ID: %s, Plugin will be executed as a check operation", ruleID),
			})
		} else if pluginInstance.ReturnType == "interface{}" {
			result.Warnings = append(result.Warnings, ValidationWarning{
				Line:    pluginLine,
				Message: fmt.Sprintf("Plugin '%s' returns interface{} type", pluginName),
				Detail:  fmt.Sprintf("Rule ID: %s, Plugin will be executed for side effects", ruleID),
			})
		}
	}
}

// validateCheckNodePluginCall validates plugin function call for checknode (must return bool)
func validateCheckNodePluginCall(pluginCall string, line int, ruleID string, result *ValidationResult) {
	// Parse the plugin function call
	pluginName, args, _, err := ParseCheckNodePluginCall(pluginCall)
	if err != nil {
		result.IsValid = false
		result.Errors = append(result.Errors, ValidationError{
			Line:    line,
			Message: "Invalid plugin call syntax",
			Detail:  fmt.Sprintf("Rule ID: %s, Error: %s", ruleID, err.Error()),
		})
		return
	}

	// Check if plugin exists
	var pluginInstance *plugin.Plugin
	if p, ok := plugin.GetPlugin(pluginName); ok {
		pluginInstance = p
	} else {
		// Check if it's a temporary component
		if _, tempExists := plugin.GetPluginNew(pluginName); tempExists {
			result.IsValid = false
			result.Errors = append(result.Errors, ValidationError{
				Line:    line,
				Message: "Cannot reference temporary plugin, please save it first",
				Detail:  fmt.Sprintf("Rule ID: %s, Plugin: %s", ruleID, pluginName),
			})
			return
		} else {
			result.IsValid = false
			result.Errors = append(result.Errors, ValidationError{
				Line:    line,
				Message: "Plugin not found",
				Detail:  fmt.Sprintf("Rule ID: %s, Plugin: %s", ruleID, pluginName),
			})
			return
		}
	}

	// Check plugin return type for checknode
	if pluginInstance.ReturnType != "bool" {
		result.IsValid = false
		result.Errors = append(result.Errors, ValidationError{
			Line:    line,
			Message: fmt.Sprintf("Plugin '%s' cannot be used in checknode", pluginName),
			Detail:  fmt.Sprintf("Rule ID: %s, Checknode plugins must return bool type, but '%s' returns %s", ruleID, pluginName, pluginInstance.ReturnType),
		})
		return
	}

	// Validate plugin parameters
	validatePluginParameters(pluginInstance, args, pluginCall, line, ruleID, result)
}

// validatePluginCall validates plugin function call syntax and parameters
func validatePluginCall(pluginCall string, line int, ruleID string, result *ValidationResult) {
	// Parse the plugin function call
	pluginName, args, err := ParseFunctionCall(pluginCall)
	if err != nil {
		result.IsValid = false
		result.Errors = append(result.Errors, ValidationError{
			Line:    line,
			Message: "Invalid plugin call syntax",
			Detail:  fmt.Sprintf("Rule ID: %s, Error: %s", ruleID, err.Error()),
		})
		return
	}

	// Check if plugin exists
	var pluginInstance *plugin.Plugin
	if p, ok := plugin.GetPlugin(pluginName); ok {
		pluginInstance = p
	} else {
		// Check if it's a temporary component
		if _, tempExists := plugin.GetPluginNew(pluginName); tempExists {
			result.IsValid = false
			result.Errors = append(result.Errors, ValidationError{
				Line:    line,
				Message: "Cannot reference temporary plugin, please save it first",
				Detail:  fmt.Sprintf("Rule ID: %s, Plugin: %s", ruleID, pluginName),
			})
			return
		} else {
			result.IsValid = false
			result.Errors = append(result.Errors, ValidationError{
				Line:    line,
				Message: "Plugin not found",
				Detail:  fmt.Sprintf("Rule ID: %s, Plugin: %s", ruleID, pluginName),
			})
			return
		}
	}

	// Validate plugin parameters
	validatePluginParameters(pluginInstance, args, pluginCall, line, ruleID, result)
}

// validatePluginParameters validates the parameters of a plugin call
func validatePluginParameters(p *plugin.Plugin, args []*PluginArg, pluginCall string, line int, ruleID string, result *ValidationResult) {
	if p == nil || len(p.Parameters) == 0 {
		// Plugin doesn't have parameter information, skip validation
		return
	}

	pluginParams := p.Parameters
	providedArgCount := len(args)
	expectedParamCount := len(pluginParams)

	// Count required parameters
	requiredParamCount := 0
	for _, param := range pluginParams {
		if param.Required {
			requiredParamCount++
		}
	}

	// Check if too few arguments provided
	if providedArgCount < requiredParamCount {
		result.IsValid = false
		result.Errors = append(result.Errors, ValidationError{
			Line:    line,
			Message: fmt.Sprintf("Not enough arguments for plugin '%s'", p.Name),
			Detail:  fmt.Sprintf("Rule ID: %s, Expected at least %d arguments, got %d. Required parameters: %s", ruleID, requiredParamCount, providedArgCount, formatRequiredParameters(pluginParams)),
		})
		return
	}

	// Special handling for known pseudo-variadic plugins
	if isPseudoVariadicPlugin(p.Name, pluginParams) {
		// For plugins like isLocalIP that use variadic but only handle specific argument counts
		expectedCount := getExpectedArgumentCount(p.Name)
		if expectedCount > 0 && providedArgCount != expectedCount {
			if providedArgCount > expectedCount {
				result.Warnings = append(result.Warnings, ValidationWarning{
					Line:    line,
					Message: fmt.Sprintf("Plugin '%s' only uses the first %d argument(s), extra arguments will be ignored", p.Name, expectedCount),
					Detail:  fmt.Sprintf("Rule ID: %s, Provided %d arguments but only %d will be used", ruleID, providedArgCount, expectedCount),
				})
			} else if providedArgCount < expectedCount {
				result.IsValid = false
				result.Errors = append(result.Errors, ValidationError{
					Line:    line,
					Message: fmt.Sprintf("Plugin '%s' expects exactly %d argument(s)", p.Name, expectedCount),
					Detail:  fmt.Sprintf("Rule ID: %s, Expected %d arguments, got %d", ruleID, expectedCount, providedArgCount),
				})
				return
			}
		}
	} else {
		// Check if too many arguments provided (for non-variadic functions)
		isVariadic := expectedParamCount > 0 && strings.HasPrefix(pluginParams[expectedParamCount-1].Type, "...")
		if !isVariadic && providedArgCount > expectedParamCount {
			result.IsValid = false
			result.Errors = append(result.Errors, ValidationError{
				Line:    line,
				Message: fmt.Sprintf("Too many arguments for plugin '%s'", p.Name),
				Detail:  fmt.Sprintf("Rule ID: %s, Expected %d arguments, got %d. Expected parameters: %s", ruleID, expectedParamCount, providedArgCount, formatExpectedParameters(pluginParams)),
			})
			return
		}
	}

	// Validate each argument type
	for i, arg := range args {
		if i >= len(pluginParams) {
			// This is for variadic parameters, which we've already checked above
			continue
		}

		param := pluginParams[i]
		expectedType := param.Type

		// Handle variadic parameters
		if strings.HasPrefix(expectedType, "...") {
			expectedType = strings.TrimPrefix(expectedType, "...")
		}

		// Basic type validation
		if !isArgumentTypeCompatible(arg, expectedType) {
			result.IsValid = false
			result.Errors = append(result.Errors, ValidationError{
				Line:    line,
				Message: fmt.Sprintf("Type mismatch for parameter '%s' of plugin '%s'", param.Name, p.Name),
				Detail:  fmt.Sprintf("Rule ID: %s, Expected type: %s, but argument appears to be: %s", ruleID, expectedType, getArgumentTypeDescription(arg)),
			})
		}
	}

	// Add warning for empty string parameters that might be intentional
	for i, arg := range args {
		if i >= len(pluginParams) {
			continue
		}
		if param := pluginParams[i]; param.Type == "string" {
			if strVal, ok := arg.Value.(string); ok && strVal == "" {
				result.Warnings = append(result.Warnings, ValidationWarning{
					Line:    line,
					Message: fmt.Sprintf("Empty string passed to parameter '%s' of plugin '%s'", param.Name, p.Name),
					Detail:  fmt.Sprintf("Rule ID: %s", ruleID),
				})
			}
		}
	}
}

// isPseudoVariadicPlugin checks if a plugin is pseudo-variadic (uses variadic syntax but only handles specific argument counts)
func isPseudoVariadicPlugin(pluginName string, params []plugin.PluginParameter) bool {
	// Check if the plugin has exactly one variadic parameter
	if len(params) == 1 && strings.HasPrefix(params[0].Type, "...") {
		// Known pseudo-variadic plugins
		pseudoVariadicPlugins := map[string]bool{
			"isLocalIP": true,
			// Add other pseudo-variadic plugins here as needed
		}
		return pseudoVariadicPlugins[pluginName]
	}
	return false
}

// getExpectedArgumentCount returns the expected argument count for known pseudo-variadic plugins
func getExpectedArgumentCount(pluginName string) int {
	switch pluginName {
	case "isLocalIP":
		return 1 // isLocalIP only processes exactly 1 argument
	default:
		return 0 // Unknown plugin, no specific requirement
	}
}

// isArgumentTypeCompatible checks if an argument is compatible with the expected type
func isArgumentTypeCompatible(arg *PluginArg, expectedType string) bool {
	if arg == nil {
		return false
	}

	// Special case for raw symbol (${RAWDATA})
	if arg.Type == 2 {
		return true // Raw data can be any type
	}

	// Special case for field reference (Type == 1)
	if arg.Type == 1 {
		return true // Field references are resolved at runtime, so we can't check type
	}

	// Check literal value types (Type == 0)
	switch expectedType {
	case "string":
		_, ok := arg.Value.(string)
		return ok
	case "int":
		switch arg.Value.(type) {
		case int, int32, int64:
			return true
		default:
			return false
		}
	case "float":
		switch arg.Value.(type) {
		case float32, float64:
			return true
		case int, int32, int64: // Integers can be converted to float
			return true
		default:
			return false
		}
	case "bool":
		_, ok := arg.Value.(bool)
		return ok
	case "interface{}":
		return true // interface{} accepts any type
	default:
		// For slice types like []string, []int, etc.
		if strings.HasPrefix(expectedType, "[]") {
			// We can't easily validate slice types from string literals
			// This would require more complex parsing
			return true
		}
		// For unknown types, assume compatible
		return true
	}
}

// getArgumentTypeDescription returns a human-readable description of the argument type
func getArgumentTypeDescription(arg *PluginArg) string {
	if arg == nil {
		return "unknown"
	}

	switch arg.Type {
	case 2:
		return "raw data (${RAWDATA})"
	case 1:
		return fmt.Sprintf("field reference (%v)", arg.Value)
	default:
		switch arg.Value.(type) {
		case string:
			return "string"
		case int, int32, int64:
			return "int"
		case float32, float64:
			return "float"
		case bool:
			return "bool"
		default:
			return fmt.Sprintf("unknown (%T)", arg.Value)
		}
	}
}

// formatRequiredParameters formats required parameters for error messages
func formatRequiredParameters(params []plugin.PluginParameter) string {
	var required []string
	for _, param := range params {
		if param.Required {
			required = append(required, fmt.Sprintf("%s (%s)", param.Name, param.Type))
		}
	}
	return strings.Join(required, ", ")
}

// formatExpectedParameters formats all expected parameters for error messages
func formatExpectedParameters(params []plugin.PluginParameter) string {
	var formatted []string
	for _, param := range params {
		paramStr := fmt.Sprintf("%s (%s)", param.Name, param.Type)
		if !param.Required {
			paramStr += " [optional]"
		}
		formatted = append(formatted, paramStr)
	}
	return strings.Join(formatted, ", ")
}

func Verify(path string, raw string) error {
	// Use common file reading function
	rawRuleset, err := common.ReadContentFromPathOrRaw(path, raw)
	if err != nil {
		return fmt.Errorf("failed to read ruleset configuration: %w", err)
	}

	valiRes, err := ValidateWithDetails("", string(rawRuleset))
	if err != nil {
		return fmt.Errorf("failed to validate resource: %w", err)
	}

	if valiRes != nil && len(valiRes.Errors) > 0 {
		first := valiRes.Errors[0]
		if first.cause != nil {
			return first.cause
		}
		return fmt.Errorf("%s", first.Message)
	}

	// Parse with new flexible ruleset syntax
	ruleset, err := ParseRuleset(rawRuleset)
	if err != nil {
		// Try to extract line number from XML error
		if strings.Contains(err.Error(), "line") {
			return fmt.Errorf("failed to parse resource: %w", err)
		}
		return fmt.Errorf("failed to parse resource: %w (line: unknown)", err)
	}

	// Build and validate the ruleset completely
	err = RulesetBuild(ruleset)
	if err != nil {
		// RulesetBuild provides detailed validation with rule context
		if strings.Contains(err.Error(), "line") {
			return fmt.Errorf("failed to validate resource: %w", err)
		}
		return fmt.Errorf("failed to validate resource: %w", err)
	}

	// Cleanup caches created during verification to prevent memory leaks
	// Verify creates temporary ruleset objects that should not persist
	if ruleset.Cache != nil {
		ruleset.Cache.Close()
		ruleset.Cache = nil
	}
	if ruleset.CacheForClassify != nil {
		ruleset.CacheForClassify.Close()
		ruleset.CacheForClassify = nil
	}
	if ruleset.cepValueStore != nil {
		_ = ruleset.cepValueStore.Close()
		ruleset.cepValueStore = nil
	}
	if ruleset.RegexResultCache != nil {
		ruleset.RegexResultCache.Clear()
		ruleset.RegexResultCache = nil
	}

	return nil
}

// NewInvalidRuleset preserves rejected configuration for display and repair.
// Runtime creation still rebuilds and validates the XML via NewFromExisting.
func NewInvalidRuleset(path, raw, id string, err error) *Ruleset {
	return &Ruleset{RulesetID: id, Path: path, RawConfig: raw, Status: common.StatusError, Err: err}
}

// NewRuleset creates a new resource from an XML file
// path: Path to the resource XML file
func NewRuleset(path string, raw string, id string) (*Ruleset, error) {
	return newRuleset(path, raw, id, "", false)
}

// NewRulesetForTesting builds a ruleset with private state and ordered input processing.
func NewRulesetForTesting(raw, id, pns string) (*Ruleset, error) {
	if pns == "" {
		pns = "TEST." + id
	}
	return newRuleset("", raw, id, pns, true)
}

func newRuleset(path, raw, id, pns string, testing bool) (*Ruleset, error) {
	rawRuleset, err := common.ReadContentFromPathOrRaw(path, raw)
	if err != nil {
		return nil, fmt.Errorf("failed to read ruleset configuration: %w", err)
	}
	if testing {
		validation, err := ValidateWithDetails("", string(rawRuleset))
		if err != nil {
			return nil, fmt.Errorf("ruleset verify error: %s %w", id, err)
		}
		if validation != nil && len(validation.Errors) > 0 {
			return nil, fmt.Errorf("ruleset verify error: %s %s", id, validation.Errors[0].Message)
		}
	} else if err := Verify(path, raw); err != nil {
		return nil, fmt.Errorf("ruleset verify error: %s %w", id, err)
	}

	ruleset, err := ParseRuleset(rawRuleset)
	if err != nil {
		return nil, fmt.Errorf("failed to parse ruleset: %w", err)
	}
	// Set RulesetID early so build-time initializers can use it (e.g. local CEP value store path).
	ruleset.RulesetID = id
	ruleset.ProjectNodeSequence = pns
	ruleset.isTestMode = testing
	ruleset.isolatedTestState = testing

	// IMPORTANT: Must call RulesetBuild to initialize all the parsed components
	err = RulesetBuild(ruleset)
	if err != nil {
		// Cleanup caches created during RulesetBuild if it failed
		// to prevent memory leaks when ruleset creation fails
		if ruleset.Cache != nil {
			ruleset.Cache.Close()
			ruleset.Cache = nil
		}
		if ruleset.CacheForClassify != nil {
			ruleset.CacheForClassify.Close()
			ruleset.CacheForClassify = nil
		}
		if ruleset.SequenceCache != nil {
			ruleset.SequenceCache.Close()
		}
		if ruleset.RegexResultCache != nil {
			ruleset.RegexResultCache.Clear()
			ruleset.RegexResultCache = nil
		}
		if ruleset.cepValueStore != nil {
			_ = ruleset.cepValueStore.Close()
			ruleset.cepValueStore = nil
		}
		return nil, fmt.Errorf("ruleset build error: %s %w", id, err)
	}

	ruleset.Path = path

	if len(ruleset.UpStream) == 0 {
		ruleset.UpStream = make(map[string]*chan map[string]interface{}, 0)
	}

	if len(ruleset.DownStream) == 0 {
		ruleset.DownStream = make(map[string]*chan map[string]interface{}, 0)
	}

	ruleset.RulesetID = id

	// Only create sampler on leader node for performance
	if common.IsLeader && !testing {
		ruleset.sampler = common.GetSampler("ruleset." + id)
	}

	// Store the raw config for later use
	ruleset.RawConfig = string(rawRuleset)

	return ruleset, nil
}

// SetStatus sets the ruleset status and error information
func (r *Ruleset) SetStatus(status common.Status, err error) {
	if err != nil {
		r.Err = err
		logger.Error("Ruleset status changed with error", "ruleset", r.RulesetID, "status", status, "error", err,
			"project_node_sequence", r.ProjectNodeSequence)
	}
	r.Status = status
	t := time.Now()
	r.StatusChangedAt = &t
}

// cleanup performs cleanup when normal stop fails or panic occurs
func (r *Ruleset) cleanup() {
	// Close stop channel if it exists and not already closed
	if r.stopChan != nil {
		select {
		case <-r.stopChan:
			// Already closed
		default:
			close(r.stopChan)
		}
		r.stopChan = nil
	}

	// Release thread pool
	if r.antsPool != nil {
		r.antsPool.Release()
		r.antsPool = nil
	}

	// Close caches
	if r.Cache != nil {
		r.Cache.Close()
		r.Cache = nil
	}

	if r.CacheForClassify != nil {
		r.CacheForClassify.Close()
		r.CacheForClassify = nil
	}
	if r.SequenceCache != nil {
		r.SequenceCache.Close()
		r.SequenceCache = nil
	}
	if r.cepValueStore != nil {
		_ = r.cepValueStore.Close()
		r.cepValueStore = nil
	}

	// Clear regex result cache
	if r.RegexResultCache != nil {
		r.RegexResultCache.Clear()
		r.RegexResultCache = nil
	}

	// Reset atomic counter
	atomic.StoreUint64(&r.processTotal, 0)
	atomic.StoreUint64(&r.lastReportedTotal, 0)

	// Clear component channel connections to prevent leaks
	r.UpStream = make(map[string]*chan map[string]interface{})
	r.ResetDownstream()
}

// NewFromExisting creates a new Ruleset instance from an existing one with a different ProjectNodeSequence
// This is used when multiple projects use the same ruleset component but with different data flow sequences
func NewFromExisting(existing *Ruleset, newProjectNodeSequence string) (*Ruleset, error) {
	if existing == nil {
		return nil, fmt.Errorf("existing ruleset is nil")
	}

	rawConfig := existing.RawConfig
	if rawConfig == "" && existing.Path != "" {
		content, readErr := common.ReadContentFromPathOrRaw(existing.Path, "")
		if readErr != nil {
			return nil, fmt.Errorf("ruleset rebuild error for existing config: %s %w", existing.RulesetID, readErr)
		}
		rawConfig = string(content)
	}

	newRuleset, err := NewRuleset("", rawConfig, existing.RulesetID)
	if err != nil {
		return nil, fmt.Errorf("ruleset rebuild error for existing config: %s %w", existing.RulesetID, err)
	}

	newRuleset.Path = existing.Path
	newRuleset.ProjectNodeSequence = newProjectNodeSequence
	newRuleset.Status = common.StatusStopped
	newRuleset.UpStream = make(map[string]*chan map[string]interface{})
	newRuleset.DownStream = make(map[string]*chan map[string]interface{})
	newRuleset.isTestMode = strings.HasPrefix(newProjectNodeSequence, "TEST.")

	return newRuleset, nil
}

// SetTestMode configures the ruleset for test mode by disabling sampling and other global state interactions
// Note: isTestMode flag is automatically set during initialization based on ProjectNodeSequence
func (r *Ruleset) SetTestMode() {
	r.isTestMode = true
	if strings.TrimSpace(r.ProjectNodeSequence) == "" {
		r.ProjectNodeSequence = "TEST." + r.RulesetID
	}
	r.sampler = nil // Disable sampling for test instances
}

func (r *Ruleset) addRuntimeError(message string) {
	if !r.isTestMode || strings.TrimSpace(message) == "" {
		return
	}

	r.runtimeErrorsMu.Lock()
	defer r.runtimeErrorsMu.Unlock()

	for _, existing := range r.runtimeErrors {
		if existing == message {
			return
		}
	}
	r.runtimeErrors = append(r.runtimeErrors, message)
}

func (r *Ruleset) GetRuntimeErrors() []string {
	r.runtimeErrorsMu.Lock()
	defer r.runtimeErrorsMu.Unlock()

	result := make([]string, len(r.runtimeErrors))
	copy(result, r.runtimeErrors)
	return result
}

// ParseFunctionCall parses a function call of the form "functionName(arg1, arg2, ...)"
func ParseFunctionCall(input string) (string, []*PluginArg, error) {
	input = strings.TrimSpace(input)

	re := regexpgo.MustCompile(`^([a-zA-Z_][a-zA-Z0-9_]*)\s*\((.*)\)$`)
	matches := re.FindStringSubmatch(input)
	if len(matches) != 3 {
		return "", nil, fmt.Errorf("invalid function call syntax: %s, must be in format func(arg1, arg2, ...)", input)
	}

	funcName := matches[1]
	argStr := matches[2]

	args, err := parseArgs(argStr)
	if err != nil {
		return "", nil, fmt.Errorf("failed to parse function arguments: %w", err)
	}

	return funcName, args, nil
}

// ParseCheckNodePluginCall parses a plugin call for check nodes, supporting negation with ! prefix
func ParseCheckNodePluginCall(input string) (string, []*PluginArg, bool, error) {
	input = strings.TrimSpace(input)

	// Check for negation prefix
	isNegated := false
	if strings.HasPrefix(input, "!") {
		isNegated = true
		input = strings.TrimSpace(input[1:]) // Remove ! and trim again
	}

	re := regexpgo.MustCompile(`^([a-zA-Z_][a-zA-Z0-9_]*)\s*\((.*)\)$`)
	matches := re.FindStringSubmatch(input)
	if len(matches) != 3 {
		return "", nil, false, fmt.Errorf("invalid function call syntax: %s, must be in format func(arg1, arg2, ...) or !func(arg1, arg2, ...)", input)
	}

	funcName := matches[1]
	argStr := matches[2]

	args, err := parseArgs(argStr)
	if err != nil {
		return "", nil, false, fmt.Errorf("failed to parse function arguments: %w", err)
	}

	return funcName, args, isNegated, nil
}

func parseArgs(s string) ([]*PluginArg, error) {
	var args []*PluginArg
	var current strings.Builder
	inQuotes := false
	var quoteChar rune
	escaped := false

	for i, ch := range s {
		// Handle escape: write current rune verbatim and clear escape flag
		if escaped {
			current.WriteRune(ch)
			escaped = false
			if i == len(s)-1 {
				arg := strings.TrimSpace(current.String())
				if arg != "" {
					val, err := parseValue(arg)
					if err != nil {
						return nil, err
					}
					args = append(args, val)
				}
			}
			continue
		}

		switch ch {
		case '\\':
			if inQuotes {
				escaped = true
			} else {
				current.WriteRune(ch)
			}
		case '"', '\'':
			if inQuotes {
				if ch == quoteChar {
					inQuotes = false
				}
				current.WriteRune(ch)
			} else {
				inQuotes = true
				quoteChar = ch
				current.WriteRune(ch)
			}
		case ',':
			if inQuotes {
				current.WriteRune(ch)
			} else {
				arg := strings.TrimSpace(current.String())
				if arg != "" {
					val, err := parseValue(arg)
					if err != nil {
						return nil, err
					}
					args = append(args, val)
				}
				current.Reset()
			}
		default:
			current.WriteRune(ch)
		}

		if i == len(s)-1 {
			arg := strings.TrimSpace(current.String())
			if arg != "" {
				val, err := parseValue(arg)
				if err != nil {
					return nil, err
				}
				args = append(args, val)
			}
		}
	}

	if inQuotes {
		return nil, errors.New("unterminated string in arguments")
	}

	return args, nil
}

func parseValue(s string) (*PluginArg, error) {
	var res PluginArg
	res.Type = 0

	if PluginArgFromRawSymbol == s {
		res.Value = s
		res.Type = 2
		return &res, nil
	}

	if (strings.HasPrefix(s, `"`) && strings.HasSuffix(s, `"`)) || (strings.HasPrefix(s, `'`) && strings.HasSuffix(s, `'`)) {
		//need check
		value := s[1 : len(s)-1]
		res.Value = value
		res.RealValue = res.Value
		return &res, nil
	}

	if s == "true" {
		res.Value = true
		res.RealValue = true
		return &res, nil
	}
	if s == "false" {
		res.Value = false
		res.RealValue = false
		return &res, nil
	}

	if i, err := strconv.Atoi(s); err == nil {
		res.Value = i
		res.RealValue = i
		return &res, nil
	}

	if f, err := strconv.ParseFloat(s, 64); err == nil {
		res.Value = f
		res.RealValue = f
		return &res, nil
	}

	// Support field references - any unquoted identifier is treated as field reference
	// Supports both simple names (field) and nested paths (parent.child)
	// Also supports escaped characters with backslash (e.g., conn.id\.resp_h)
	if matched, _ := regexpgo.MatchString(`^[a-zA-Z_][a-zA-Z0-9_.\\]*$`, s); matched {
		res.Value = s
		res.KeyList = common.StringToList(s)
		res.Type = 1
		return &res, nil
	}

	return nil, fmt.Errorf("unsupported argument: %s", s)
}

// RulesetBuild parses and validates a Ruleset with new flexible rule syntax, initializing all field paths and check functions.
func RulesetBuild(ruleset *Ruleset) error {
	var err error
	//for init local cache, local cache only work for threshold check
	var createLocalCache = false
	var createLocalCacheForClassify = false

	if strings.TrimSpace(ruleset.Type) == "" || strings.TrimSpace(ruleset.Type) == "DETECTION" {
		ruleset.IsDetection = true
	} else if strings.TrimSpace(ruleset.Type) == "EXCLUDE" {
		ruleset.IsDetection = false
	} else {
		return errors.New("resource type only support exclude or detection")
	}

	for i := range ruleset.Rules {
		rule := &ruleset.Rules[i]

		// Validate required fields for rule
		if strings.TrimSpace(rule.ID) == "" {
			return errors.New("rule id cannot be empty")
		}

		for i2 := range ruleset.Rules {
			if strings.TrimSpace(ruleset.Rules[i2].ID) == strings.TrimSpace(rule.ID) && i != i2 {
				return errors.New("rule id cannot be repeated")
			}
		}

		// Process checklists in ChecklistMap
		for id, checklist := range rule.ChecklistMap {
			// Validate that checklist has at least one check node or threshold node
			if checklist.nodeCount() == 0 {
				return errors.New("checklist must have at least one check node or threshold node: " + rule.ID)
			}

			if err := checklist.prepareCondition(); err != nil {
				return fmt.Errorf("checklist in rule %q: %w", rule.ID, err)
			}

			// Process check nodes in this checklist
			for j := range checklist.CheckNodes {
				node := &checklist.CheckNodes[j]
				err := processCheckNode(node, &checklist, rule.ID)
				if err != nil {
					return err
				}
			}

			// Process threshold nodes in this checklist
			for j := range checklist.ThresholdNodes {
				threshold := &checklist.ThresholdNodes[j]

				// Parse threshold group by fields
				if threshold.group_by != "" {
					threshold.GroupByList = make(map[string][]string)
					groupByFields := strings.Split(threshold.group_by, ",")
					for _, field := range groupByFields {
						field = strings.TrimSpace(field)
						if field != "" {
							threshold.GroupByList[field] = common.StringToList(field)
						}
					}
				}

				// Parse threshold range
				if threshold.Range != "" {
					rangeInt, err := common.ParseDurationToSecondsInt(threshold.Range)
					if err != nil {
						return errors.New("threshold parse range err: " + err.Error() + ", rule id: " + rule.ID)
					}
					threshold.RangeInt = rangeInt
				}

				// Set threshold group ID - use same format as standalone threshold for consistency
				threshold.GroupByID = ruleset.RulesetID + ":" + rule.ID

				// Initialize cache if needed for checklist thresholds
				if threshold.LocalCache && !createLocalCache {
					ruleset.Cache = newLocalThresholdCounter()
					createLocalCache = true
				}

				if threshold.CountType == "CLASSIFY" && !createLocalCacheForClassify {
					ruleset.CacheForClassify = newLocalClassifyCounter()
					createLocalCacheForClassify = true
				}

				// Parse count field for SUM and CLASSIFY types
				if threshold.CountType == "SUM" || threshold.CountType == "CLASSIFY" {
					if threshold.CountField != "" {
						threshold.CountFieldList = common.StringToList(strings.TrimSpace(threshold.CountField))
					}
				}
			}

			// Sort check nodes for optimization
			checklist.CheckNodes = sortCheckNodes(checklist.CheckNodes)
			// Node order is final here, so the condition can be indexed.
			checklist.compileIndexedCondition()
			// Update the checklist in the map
			rule.ChecklistMap[id] = checklist
		}

		// Process standalone check nodes in CheckMap
		for id, checkNode := range rule.CheckMap {
			err := processCheckNode(&checkNode, nil, rule.ID)
			if err != nil {
				return err
			}
			// Update the check node in the map
			rule.CheckMap[id] = checkNode
		}

		// Process appends in AppendsMap
		for id, appendNode := range rule.AppendsMap {
			appendType := strings.TrimSpace(appendNode.Type)
			appendValue := strings.TrimSpace(appendNode.Value)

			if appendType != "" && appendType != "PLUGIN" {
				return errors.New("append type must be empty or 'PLUGIN': " + rule.ID)
			}

			if appendNode.FieldName == "" {
				return errors.New("append field name cannot be empty: " + rule.ID)
			}

			if appendNode.Type == "PLUGIN" {
				pluginName, args, err := ParseFunctionCall(appendValue)
				if err != nil {
					return err
				}

				if p, ok := plugin.GetPlugin(pluginName); ok {
					appendNode.Plugin = p
				} else {
					// Check if it's a temporary component, temporary components should not be referenced
					if _, tempExists := plugin.GetPluginNew(pluginName); tempExists {
						return errors.New("cannot reference temporary plugin '" + pluginName + "', please save it first")
					}
					return errors.New("not found this plugin: " + pluginName)
				}

				appendNode.PluginArgs = args
			}
			// Update the append node in the map
			rule.AppendsMap[id] = appendNode
		}

		// Process plugins in PluginMap
		for id, pluginNode := range rule.PluginMap {
			value := strings.TrimSpace(pluginNode.Value)

			if value == "" {
				return errors.New("plugin value cannot be empty: " + rule.ID)
			}

			pluginName, args, err := ParseFunctionCall(value)
			if err != nil {
				return err
			}

			if p, ok := plugin.GetPlugin(pluginName); ok {
				pluginNode.Plugin = p
			} else {
				// Check if it's a temporary component, temporary components should not be referenced
				if _, tempExists := plugin.GetPluginNew(pluginName); tempExists {
					return errors.New("cannot reference temporary plugin '" + pluginName + "', please save it first")
				}
				return errors.New("not found this plugin: " + pluginName)
			}

			pluginNode.PluginArgs = args
			// Update the plugin node in the map
			rule.PluginMap[id] = pluginNode
		}

		// Process modifies in ModifyMap
		for id, modifyNode := range rule.ModifyMap {
			mtype := strings.TrimSpace(modifyNode.Type)
			if !(mtype == "" || mtype == "PLUGIN") {
				return errors.New("modify type must be empty or 'PLUGIN': " + rule.ID)
			}

			if mtype == "" {
				// Literal mode: field is required; no plugin parsing
				if strings.TrimSpace(modifyNode.FieldName) == "" {
					return errors.New("modify field cannot be empty when type is empty: " + rule.ID)
				}
				// No further processing needed at build time
			} else {
				// PLUGIN mode
				value := strings.TrimSpace(modifyNode.Value)
				if value == "" {
					return errors.New("modify value cannot be empty when type is 'PLUGIN': " + rule.ID)
				}

				pluginName, args, err := ParseFunctionCall(value)
				if err != nil {
					return err
				}

				if p, ok := plugin.GetPlugin(pluginName); ok {
					modifyNode.Plugin = p
				} else {
					// Check if it's a temporary component, temporary components should not be referenced
					if _, tempExists := plugin.GetPluginNew(pluginName); tempExists {
						return errors.New("cannot reference temporary plugin '" + pluginName + "', please save it first")
					}
					return errors.New("not found this plugin: " + pluginName)
				}

				modifyNode.PluginArgs = args
			}

			// Update the modify node in the map
			rule.ModifyMap[id] = modifyNode
		}

		// Process thresholds in ThresholdMap
		for id, threshold := range rule.ThresholdMap {
			if threshold.group_by == "" && threshold.Range == "" && threshold.Value == 0 {
				// No threshold configured, skip
				continue
			}

			if threshold.group_by == "" {
				return errors.New("threshold group_by cannot be empty: " + rule.ID)
			}
			if threshold.Range == "" {
				return errors.New("threshold range cannot be empty: " + rule.ID)
			}
			if threshold.Value <= 0 {
				return errors.New("threshold value must be a positive integer (greater than 0): " + rule.ID)
			}

			if !(threshold.CountType == "" || threshold.CountType == "SUM" || threshold.CountType == "CLASSIFY") {
				return errors.New("threshold count_type must be empty (default count mode), 'SUM', or 'CLASSIFY': " + rule.ID)
			}

			if threshold.CountType == "SUM" || threshold.CountType == "CLASSIFY" {
				if threshold.CountField == "" {
					return errors.New("threshold count_field cannot be empty when count_type is 'SUM' or 'CLASSIFY': " + rule.ID)
				} else {
					// Parse threshold count field path
					threshold.CountFieldList = common.StringToList(strings.TrimSpace(threshold.CountField))
				}
			}

			threshold.RangeInt, err = common.ParseDurationToSecondsInt(threshold.Range)
			if err != nil {
				return errors.New("threshold parse range err: " + err.Error() + ", rule id: " + rule.ID)
			}

			threshold.GroupByID = ruleset.RulesetID + ":" + rule.ID

			if !createLocalCache {
				ruleset.Cache = newLocalThresholdCounter()
				createLocalCache = true
			}

			if threshold.CountType == "CLASSIFY" {
				if !createLocalCacheForClassify {
					ruleset.CacheForClassify = newLocalClassifyCounter()
					createLocalCacheForClassify = true
				}
			}

			// Parse threshold group by fields
			thresholdGroupBYList := strings.Split(strings.TrimSpace(threshold.group_by), ",")
			threshold.GroupByList = make(map[string][]string, len(thresholdGroupBYList))
			for i := range thresholdGroupBYList {
				tmpList := common.StringToList(thresholdGroupBYList[i])
				threshold.GroupByList[thresholdGroupBYList[i]] = make([]string, len(tmpList))
				threshold.GroupByList[thresholdGroupBYList[i]] = tmpList
			}
			// Update the threshold in the map
			rule.ThresholdMap[id] = threshold
		}

		// Process iterators in IteratorMap
		for id, iterator := range rule.IteratorMap {
			// Parse iterator field path
			if iterator.Field != "" {
				iterator.FieldList = common.StringToList(strings.TrimSpace(iterator.Field))
			}

			// Process check nodes within iterator
			for j := range iterator.CheckNodes {
				node := &iterator.CheckNodes[j]
				err := processCheckNode(node, nil, rule.ID)
				if err != nil {
					return err
				}
			}

			// Process threshold nodes within iterator
			for j := range iterator.ThresholdNodes {
				threshold := &iterator.ThresholdNodes[j]

				// Parse threshold group by fields
				if threshold.group_by != "" {
					threshold.GroupByList = make(map[string][]string)
					groupByFields := strings.Split(threshold.group_by, ",")
					for _, field := range groupByFields {
						field = strings.TrimSpace(field)
						if field != "" {
							threshold.GroupByList[field] = common.StringToList(field)
						}
					}
				}

				// Parse threshold range
				if threshold.Range != "" {
					rangeInt, err := common.ParseDurationToSecondsInt(threshold.Range)
					if err != nil {
						return errors.New("iterator threshold parse range err: " + err.Error() + ", rule id: " + rule.ID)
					}
					threshold.RangeInt = rangeInt
				}

				// Set threshold group ID for iterator thresholds
				threshold.GroupByID = ruleset.RulesetID + ":" + rule.ID

				// Initialize cache if needed for iterator thresholds
				if threshold.LocalCache && !createLocalCache {
					ruleset.Cache = newLocalThresholdCounter()
					createLocalCache = true
				}

				if threshold.CountType == "CLASSIFY" && !createLocalCacheForClassify {
					ruleset.CacheForClassify = newLocalClassifyCounter()
					createLocalCacheForClassify = true
				}

				// Parse count field for SUM and CLASSIFY types
				if threshold.CountType == "SUM" || threshold.CountType == "CLASSIFY" {
					if threshold.CountField != "" {
						threshold.CountFieldList = common.StringToList(strings.TrimSpace(threshold.CountField))
					}
				}
			}

			// Update the iterator in the map
			rule.IteratorMap[id] = iterator
		}

		// Process checklists within iterator
		for id, iterator := range rule.IteratorMap {
			for j := range iterator.Checklists {
				cl := &iterator.Checklists[j]
				if err := cl.prepareCondition(); err != nil {
					return fmt.Errorf("iterator checklist in rule %q: %w", rule.ID, err)
				}
				for k := range cl.CheckNodes {
					node := &cl.CheckNodes[k]
					if err := processCheckNode(node, cl, rule.ID); err != nil {
						return err
					}
				}
				for k := range cl.ThresholdNodes {
					threshold := &cl.ThresholdNodes[k]
					if threshold.group_by != "" {
						threshold.GroupByList = make(map[string][]string)
						groupByFields := strings.Split(threshold.group_by, ",")
						for _, field := range groupByFields {
							field = strings.TrimSpace(field)
							if field != "" {
								threshold.GroupByList[field] = common.StringToList(field)
							}
						}
					}
					if threshold.Range != "" {
						rangeInt, err := common.ParseDurationToSecondsInt(threshold.Range)
						if err != nil {
							return errors.New("iterator checklist threshold parse range err: " + err.Error() + ", rule id: " + rule.ID)
						}
						threshold.RangeInt = rangeInt
					}
					threshold.GroupByID = ruleset.RulesetID + ":" + rule.ID

					if threshold.LocalCache && !createLocalCache {
						ruleset.Cache = newLocalThresholdCounter()
						createLocalCache = true
					}
					if threshold.CountType == "CLASSIFY" && !createLocalCacheForClassify {
						ruleset.CacheForClassify = newLocalClassifyCounter()
						createLocalCacheForClassify = true
					}
					if threshold.CountType == "SUM" || threshold.CountType == "CLASSIFY" {
						if threshold.CountField != "" {
							threshold.CountFieldList = common.StringToList(strings.TrimSpace(threshold.CountField))
						}
					}
				}
			}
			// Update iterator back (in case of pointer changes)
			rule.IteratorMap[id] = iterator
		}

		// Process del operations in DelMap (no additional processing needed as DelMap already contains parsed field paths)

		// Process sequences in SequenceMap
		for id, seq := range rule.SequenceMap {
			// Parse the condition expression
			cepCondition, err := ParseCEPCondition(seq.ConditionExpr)
			if err != nil {
				return fmt.Errorf("sequence condition parse error in rule '%s': %w", rule.ID, err)
			}
			seq.Condition = cepCondition

			// Parse the 'within' duration
			withinSec, err := common.ParseDurationToSecondsInt(seq.Within)
			if err != nil {
				return fmt.Errorf("sequence 'within' parse error in rule '%s': %w", rule.ID, err)
			}
			seq.WithinSec = withinSec
			seq.WithinMs = int64(withinSec) * 1000
			// A larger window cannot constrain a span between positive Unix nanosecond timestamps.
			if int64(withinSec) <= math.MaxInt64/int64(time.Second) {
				cepCondition.eventTimeWindow = time.Duration(withinSec) * time.Second
			}

			// Set GroupByID for state key prefix
			seq.GroupByID = ruleset.RulesetID + ":" + rule.ID

			// Parse sequence-level group_by
			if seq.GroupBy != "" {
				fields := strings.Split(seq.GroupBy, ",")
				seq.GroupByList = make([]string, 0, len(fields))
				seq.GroupByFieldPaths = make([][]string, 0, len(fields))
				for _, f := range fields {
					f = strings.TrimSpace(f)
					if f != "" {
						seq.GroupByList = append(seq.GroupByList, f)
						seq.GroupByFieldPaths = append(seq.GroupByFieldPaths, common.StringToList(f))
					}
				}
			}

			// Validate: all event IDs in condition must have a corresponding <event> definition
			for eventID := range cepCondition.AllEvents {
				if _, exists := seq.Events[eventID]; !exists {
					return fmt.Errorf("sequence condition references undefined event '%s' in rule '%s'", eventID, rule.ID)
				}
			}
			// Validate: all <event> definitions must be referenced in the condition
			for eventID := range seq.Events {
				if !cepCondition.AllEvents[eventID] {
					return fmt.Errorf("event '%s' is defined but not referenced in sequence condition in rule '%s'", eventID, rule.ID)
				}
			}

			// Process each event definition
			hasNoGroupBy := false
			groupByFieldCount := -1
			for _, eventID := range seq.EventOrder {
				eventDef := seq.Events[eventID]

				// Parse per-event group_by
				if eventDef.GroupBy != "" {
					fields := strings.Split(eventDef.GroupBy, ",")
					eventDef.GroupByList = make([]string, 0, len(fields))
					eventDef.GroupByFieldPaths = make([][]string, 0, len(fields))
					for _, f := range fields {
						f = strings.TrimSpace(f)
						if f != "" {
							eventDef.GroupByList = append(eventDef.GroupByList, f)
							eventDef.GroupByFieldPaths = append(eventDef.GroupByFieldPaths, common.StringToList(f))
						}
					}
				}
				if eventDef.EventTime != "" {
					eventDef.EventTimeFieldPath = common.StringToList(eventDef.EventTime)
				}

				// Determine effective group_by for this event
				effectiveGroupBy := eventDef.GroupByList
				if len(effectiveGroupBy) == 0 {
					effectiveGroupBy = seq.GroupByList
				}
				if len(effectiveGroupBy) == 0 {
					hasNoGroupBy = true
				} else {
					// Validate field count consistency across events.
					// Note: field names may differ across events (e.g., "src_ip" vs "client_ip")
					// as long as they represent the same logical correlation entity.
					if groupByFieldCount == -1 {
						groupByFieldCount = len(effectiveGroupBy)
					} else if len(effectiveGroupBy) != groupByFieldCount {
						return fmt.Errorf("inconsistent group_by field count across events in sequence in rule '%s': expected %d, got %d for event '%s'",
							rule.ID, groupByFieldCount, len(effectiveGroupBy), eventID)
					}
				}

				// Process check nodes in the event
				for j := range eventDef.CheckNodes {
					node := &eventDef.CheckNodes[j]
					err := processCheckNode(node, nil, rule.ID)
					if err != nil {
						return fmt.Errorf("error in event '%s' of rule '%s': %w", eventID, rule.ID, err)
					}
				}

				// Process checklists in the event
				for j := range eventDef.Checklists {
					cl := &eventDef.Checklists[j]
					if err := cl.prepareCondition(); err != nil {
						return fmt.Errorf("checklist in event %q of rule %q: %w", eventID, rule.ID, err)
					}
					for k := range cl.CheckNodes {
						node := &cl.CheckNodes[k]
						err := processCheckNode(node, cl, rule.ID)
						if err != nil {
							return fmt.Errorf("error in checklist of event '%s' in rule '%s': %w", eventID, rule.ID, err)
						}
					}
					// Process threshold nodes in checklist
					for k := range cl.ThresholdNodes {
						threshold := &cl.ThresholdNodes[k]
						if threshold.group_by != "" {
							threshold.GroupByList = make(map[string][]string)
							groupByFields := strings.Split(threshold.group_by, ",")
							for _, field := range groupByFields {
								field = strings.TrimSpace(field)
								if field != "" {
									threshold.GroupByList[field] = common.StringToList(field)
								}
							}
						}
						if threshold.Range != "" {
							rangeInt, err := common.ParseDurationToSecondsInt(threshold.Range)
							if err != nil {
								return fmt.Errorf("threshold range error in event '%s' of rule '%s': %w", eventID, rule.ID, err)
							}
							threshold.RangeInt = rangeInt
						}
						threshold.GroupByID = ruleset.RulesetID + ":" + rule.ID

						if threshold.LocalCache && !createLocalCache {
							ruleset.Cache = newLocalThresholdCounter()
							createLocalCache = true
						}
						if threshold.CountType == "CLASSIFY" && !createLocalCacheForClassify {
							ruleset.CacheForClassify = newLocalClassifyCounter()
							createLocalCacheForClassify = true
						}
						if threshold.CountType == "SUM" || threshold.CountType == "CLASSIFY" {
							if threshold.CountField != "" {
								threshold.CountFieldList = common.StringToList(strings.TrimSpace(threshold.CountField))
							}
						}
					}
				}

				// Process thresholds in the event
				for j := range eventDef.Thresholds {
					threshold := &eventDef.Thresholds[j]
					if threshold.group_by != "" {
						threshold.GroupByList = make(map[string][]string)
						groupByFields := strings.Split(threshold.group_by, ",")
						for _, field := range groupByFields {
							field = strings.TrimSpace(field)
							if field != "" {
								threshold.GroupByList[field] = common.StringToList(field)
							}
						}
					}
					if threshold.Range != "" {
						rangeInt, err := common.ParseDurationToSecondsInt(threshold.Range)
						if err != nil {
							return fmt.Errorf("threshold range error in event '%s' of rule '%s': %w", eventID, rule.ID, err)
						}
						threshold.RangeInt = rangeInt
					}
					threshold.GroupByID = ruleset.RulesetID + ":" + rule.ID

					if threshold.LocalCache && !createLocalCache {
						ruleset.Cache = newLocalThresholdCounter()
						createLocalCache = true
					}
					if threshold.CountType == "CLASSIFY" && !createLocalCacheForClassify {
						ruleset.CacheForClassify = newLocalClassifyCounter()
						createLocalCacheForClassify = true
					}
					if threshold.CountType == "SUM" || threshold.CountType == "CLASSIFY" {
						if threshold.CountField != "" {
							threshold.CountFieldList = common.StringToList(strings.TrimSpace(threshold.CountField))
						}
					}
				}
			}

			// Validate: group_by is required — must be set on <sequence> or on every <event>
			if len(seq.GroupByList) == 0 && hasNoGroupBy {
				return fmt.Errorf("sequence group_by is required: set group_by on <sequence> or on every <event> in rule '%s'", rule.ID)
			}

			// Check if this sequence has absence stages (for absence scanner)
			if cepCondition.HasAbsenceStages() {
				ruleset.hasAbsenceSequences = true
			}

			// Initialize local cache for sequence if needed
			if (seq.LocalCache || ruleset.isolatedTestState) && ruleset.SequenceCache == nil {
				ruleset.SequenceCache, err = ristretto.NewCache(&ristretto.Config[string, *SequenceState]{
					NumCounters: 1_000_000,
					MaxCost:     1024 * 1024 * 32, // 32MB
					BufferItems: 64,
				})
				if err != nil {
					return fmt.Errorf("failed to create sequence local cache: %w", err)
				}
			}

			// Store back
			rule.SequenceMap[id] = seq
		}
	}

	// Initialize CEP state manager if any rule has sequences
	hasSequences := false
	seqUseLocal := -1 // -1=unset, 0=false, 1=true
	for _, rule := range ruleset.Rules {
		for _, seq := range rule.SequenceMap {
			hasSequences = true
			localVal := 0
			if seq.LocalCache {
				localVal = 1
			}
			if seqUseLocal == -1 {
				seqUseLocal = localVal
			} else if seqUseLocal != localVal {
				return fmt.Errorf("inconsistent local_cache settings across sequences: all sequences in a ruleset must use the same local_cache value")
			}
		}
	}
	if hasSequences {
		useLocalCache := seqUseLocal == 1 || ruleset.isolatedTestState
		ruleset.seqStateManager = NewCEPStateManager(useLocalCache, ruleset.SequenceCache)
		if useLocalCache && !ruleset.isolatedTestState {
			ruleset.cepValueStore, err = NewPebbleCEPValueStore(ruleset.RulesetID)
			if err != nil {
				return fmt.Errorf("failed to initialize local CEP value store: %w", err)
			}
		}
	}

	// Build rule lookup map for faster absence scan path
	ruleset.ruleByID = make(map[string]*Rule, len(ruleset.Rules))
	for i := range ruleset.Rules {
		ruleset.ruleByID[ruleset.Rules[i].ID] = &ruleset.Rules[i]
	}

	markRepeatedChecklistRegexes(ruleset.Rules)
	markRepeatedEqualityLists(ruleset.Rules)

	// Initialize regex result cache
	if ruleset.RegexResultCache == nil {
		ruleset.RegexResultCache = NewRegexResultCache(1000) // Default capacity: 1000 entries
	}

	return nil
}

// walkChecks visits every check node of a ruleset. Checks held by value in
// rule.CheckMap are written back, so callers may mutate the node they receive.
func walkChecks(rules []Rule, fn func(*CheckNodes)) {
	for _, rule := range rules {
		for _, checklist := range rule.ChecklistMap {
			for i := range checklist.CheckNodes {
				fn(&checklist.CheckNodes[i])
			}
		}
		// Standalone checks run through the same node executor and share the
		// per-event cache, so they join the same grouping.
		for id, checkNode := range rule.CheckMap {
			fn(&checkNode)
			rule.CheckMap[id] = checkNode
		}
	}
}

// markRepeatedChecks stamps a shared memo slot on every group of checks that ask
// the same compile-time question. group reports the grouping key; a group of one
// is never stamped, because it would pay for a lookup and save nothing.
//
// Two passes: the first only counts groups (nothing is mutated while the map
// values are still being read), the second stamps slots. Nothing holds a pointer
// across a map write-back, because rule.CheckMap stores checks by value.
func markRepeatedChecks(rules []Rule, kind string, group func(*CheckNodes) (string, bool)) func(*CheckNodes) string {
	counts := make(map[string]int)
	order := make([]string, 0, 8)
	walkChecks(rules, func(node *CheckNodes) {
		key, ok := group(node)
		if !ok {
			return
		}
		if counts[key] == 0 {
			order = append(order, key)
		}
		counts[key]++
	})

	// Slots are assigned in first-encounter order so a rebuild is deterministic.
	slot := make(map[string]string, len(order))
	for _, key := range order {
		if counts[key] > 1 {
			slot[key] = memoSlotKey(kind, len(slot)+1)
		}
	}

	return func(node *CheckNodes) string {
		if key, ok := group(node); ok {
			return slot[key]
		}
		return ""
	}
}

// Mark only static regex checks that can benefit from reuse within one event.
//
// Checks that apply the same static pattern to the same field share one memo
// slot. The slot is rendered as a compact key, so a memo lookup hashes a few
// bytes instead of the whole field path plus pattern.
func markRepeatedChecklistRegexes(rules []Rule) {
	slots := markRepeatedChecks(rules, "regex", func(node *CheckNodes) (string, bool) {
		if node.Regex == nil || node.Logic != "" {
			return "", false
		}
		return "regex\x00" + strings.TrimSpace(node.Field) + "\x00" + node.Value, true
	})
	walkChecks(rules, func(node *CheckNodes) { node.regexMemoKey = slots(node) })
}

// Mark equality OR-checks whose candidate list is a compile-time constant and
// shared with a sibling. Such a check re-scans the whole list for every rule
// that restates it; one slot per distinct question answers them all.
//
// Type, field, delimiter and candidate list all take part in the key: any of
// them changing the answer means the checks are not interchangeable.
func markRepeatedEqualityLists(rules []Rule) {
	eligible := func(node *CheckNodes) (string, bool) {
		if node.Type != "EQU" && node.Type != "NCS_EQU" {
			return "", false
		}
		if node.Logic != "OR" || len(node.DelimiterFieldList) == 0 {
			return "", false
		}
		for _, candidate := range node.DelimiterFieldList {
			if hasFromRawPrefix(candidate) {
				return "", false
			}
		}
		return "value\x00" + node.Type + "\x00" + strings.TrimSpace(node.Field) +
			"\x00" + strings.Join(node.DelimiterFieldList, "\x00"), true
	}
	slots := markRepeatedChecks(rules, "value", eligible)
	walkChecks(rules, func(node *CheckNodes) {
		node.valueMemoKey = slots(node)
		node.valueLowerSet = staticLowerSet(node)
	})
}

// staticLowerSet precomputes an ASCII case-folded lookup for a large static
// equality list, or nil when the list is small, dynamic, or contains non-ASCII.
//
// EQU and NCS_EQU both compare with strings.EqualFold. When the field and the
// candidates are all ASCII, fold equality is exactly ASCII case folding, so the
// lookup and the scan agree on every input.
func staticLowerSet(node *CheckNodes) map[string]struct{} {
	if node.Type != "EQU" && node.Type != "NCS_EQU" {
		return nil
	}
	if node.Logic != "OR" || len(node.DelimiterFieldList) < 8 {
		return nil
	}
	set := make(map[string]struct{}, len(node.DelimiterFieldList))
	for _, candidate := range node.DelimiterFieldList {
		if hasFromRawPrefix(candidate) || !isASCIIString(candidate) {
			return nil
		}
		set[asciiLowerString(candidate)] = struct{}{}
	}
	return set
}

// memoSlotKey renders the event-cache key for one slot. Keys live in the same
// map as the "_$" value entries, so they keep a NUL prefix that no field path
// can produce.
func memoSlotKey(kind string, slot int) string {
	return "\x00" + kind + "\x00" + strconv.Itoa(slot)
}

func (cl *Checklist) nodeCount() int {
	return len(cl.CheckNodes) + len(cl.ThresholdNodes) + len(cl.iterators)
}

// Preserve existing mandatory guards unless the outer condition explicitly
// names the iterator's only check. Multiple per-item tests cannot be lifted
// independently: they must still match the same array element.
func (cl *Checklist) bindIterator(iter Iterator, operationID int) bool {
	if cl.ConditionAST == nil || len(iter.CheckNodes) != 1 || len(iter.ThresholdNodes) != 0 || len(iter.Checklists) != 0 {
		return false
	}
	id := iter.CheckNodes[0].ID
	if id == "" || !cl.ConditionAST.AllLiteral[id] {
		return false
	}
	cl.iterators = append(cl.iterators, checklistIterator{id: id, operationID: operationID})
	return true
}

// compileIndexedCondition pre-resolves every reference in the condition to a
// slice position, so evaluation indexes a bool slice instead of hashing node
// IDs. Results must be collected in the order used here: check nodes first,
// then thresholds and iterator results. Duplicate IDs keep the
// map path. Must run after node order is final.
func (cl *Checklist) compileIndexedCondition() {
	ast := cl.ConditionAST
	if ast == nil || ast.ExprAST == nil {
		return
	}
	ast.IndexedIDs = nil
	ast.IndexedExpr = nil

	ids := make([]string, 0, cl.nodeCount())
	index := make(map[string]int, cap(ids))
	for i := range cl.CheckNodes {
		id := cl.CheckNodes[i].ID
		if _, duplicate := index[id]; duplicate {
			return
		}
		index[id] = len(ids)
		ids = append(ids, id)
	}
	for i := range cl.ThresholdNodes {
		id := cl.ThresholdNodes[i].ID
		if id == "" {
			id = fmt.Sprintf("threshold_%d", i)
		}
		if _, duplicate := index[id]; duplicate {
			return
		}
		index[id] = len(ids)
		ids = append(ids, id)
	}

	for _, iter := range cl.iterators {
		index[iter.id] = len(ids)
		ids = append(ids, iter.id)
	}

	indexed, _ := indexAST(ast.ExprAST, index)
	ast.IndexedIDs = ids
	ast.IndexedExpr = indexed
}

func (cl *Checklist) compileCondition() error {
	condition := strings.TrimSpace(cl.Condition)
	if condition == "" {
		return nil
	}
	if _, _, ok := ConditionRegex.Find(condition); !ok {
		return fmt.Errorf("invalid checklist condition %q", condition)
	}
	ast := GetAST(condition)
	if ast.Err != nil {
		return fmt.Errorf("invalid checklist condition %q: %w", condition, ast.Err)
	}
	cl.ConditionAST = ast
	cl.ConditionFlag = true
	return nil
}

// ErrUnknownConditionReference cannot be resolved by retrying the same XML.
var ErrUnknownConditionReference = errors.New("unknown checklist condition reference")

func (cl *Checklist) conditionIDs() (map[string]bool, error) {
	ids := make(map[string]bool, cl.nodeCount())
	for _, node := range cl.CheckNodes {
		ids[node.ID] = true
	}
	for i, threshold := range cl.ThresholdNodes {
		id := threshold.ID
		if id == "" {
			id = fmt.Sprintf("threshold_%d", i)
		}
		ids[id] = true
	}
	for _, iter := range cl.iterators {
		if ids[iter.id] {
			return nil, fmt.Errorf("duplicate checklist condition ID %q", iter.id)
		}
		ids[iter.id] = true
	}
	return ids, nil
}

func (cl *Checklist) validateConditionReferences() error {
	if !cl.ConditionFlag {
		return nil
	}
	ids, err := cl.conditionIDs()
	if err != nil {
		return err
	}
	for _, token := range cl.ConditionAST.Tokens {
		if token.Type == Literal && !ids[token.Data] {
			return fmt.Errorf("%w %q", ErrUnknownConditionReference, token.Data)
		}
	}
	return nil
}

func (cl *Checklist) prepareCondition() error {
	if cl.ConditionAST == nil {
		if err := cl.compileCondition(); err != nil {
			return err
		}
	}
	if cl.ConditionFlag {
		cl.ConditionMap = make(map[string]bool, cl.nodeCount())
	}
	return cl.validateConditionReferences()
}

// processCheckNode handles the common logic for processing check nodes
func processCheckNode(node *CheckNodes, checklist *Checklist, ruleID string) error {
	node.FieldList = common.StringToList(strings.TrimSpace(node.Field))

	if checklist != nil && checklist.ConditionFlag {
		id := strings.TrimSpace(node.ID)
		node.ID = id

		if id == "" {
			return errors.New("check node id cannot be empty: " + ruleID)
		}

		if _, ok := checklist.ConditionMap[id]; ok {
			return errors.New("check node id cannot be repeated: " + ruleID)
		} else {
			checklist.ConditionMap[id] = false
		}
	}

	switch strings.TrimSpace(node.Type) {
	case "PLUGIN":
		node.ruleID = ruleID
		pluginName, args, isNegated, err := ParseCheckNodePluginCall(node.Value)
		if err != nil {
			return err
		}

		if p, ok := plugin.GetPlugin(pluginName); ok {
			// Use the original plugin instance to ensure statistics are recorded correctly
			node.Plugin = p
			// Store negation flag separately since we can't modify the original plugin
			node.IsNegated = isNegated
		} else {
			// Check if it's a temporary component, temporary components should not be referenced
			if _, tempExists := plugin.GetPluginNew(pluginName); tempExists {
				return errors.New("cannot reference temporary plugin '" + pluginName + "', please save it first (rule id: " + ruleID + ")")
			}
			return errors.New("not found this plugin: " + pluginName + " rule id: " + ruleID)
		}

		node.PluginArgs = args

	case "END":
		node.CheckFunc = END
	case "START":
		node.CheckFunc = START
	case "NEND":
		node.CheckFunc = NEND
	case "NSTART":
		node.CheckFunc = NSTART
	case "INCL":
		node.CheckFunc = INCL
	case "NI":
		node.CheckFunc = NI
	case "NCS_END":
		node.CheckFunc = NCS_END
	case "NCS_START":
		node.CheckFunc = NCS_START
	case "NCS_NEND":
		node.CheckFunc = NCS_NEND
	case "NCS_NSTART":
		node.CheckFunc = NCS_NSTART
	case "NCS_INCL":
		node.CheckFunc = NCS_INCL
	case "NCS_NI":
		node.CheckFunc = NCS_NI
	case "MT":
		node.CheckFunc = MT
	case "LT":
		node.CheckFunc = LT
	case "REGEX":
		// REGEX handled below
	case "ISNULL":
		node.CheckFunc = ISNULL
	case "NOTNULL":
		node.CheckFunc = NOTNULL
	case "EQU":
		node.CheckFunc = EQU
	case "NEQ":
		node.CheckFunc = NEQ
	case "NCS_EQU":
		node.CheckFunc = NCS_EQU
	case "NCS_NEQ":
		node.CheckFunc = NCS_NEQ
	default:
		return errors.New("unknown check node type: " + node.Type + ", rule id: " + ruleID)
	}

	if node.Logic != "" || node.Delimiter != "" {
		if node.Logic == "" {
			return errors.New("logic cannot be empty: " + ruleID)
		}

		if node.Logic != "AND" && node.Logic != "OR" {
			return errors.New("check node logic must be 'AND' or 'OR': " + ruleID)
		}

		if node.Delimiter == "" {
			return errors.New("delimiter cannot be empty: " + ruleID)
		}

		if strings.Contains(strings.TrimSpace(node.Value), node.Delimiter) {
			node.DelimiterFieldList = strings.Split(strings.TrimSpace(node.Value), node.Delimiter)
		} else {
			return errors.New("check node value does not contain delimiter: " + ruleID)
		}
	}

	if node.Type == "REGEX" && node.Regex == nil && node.DelimiterRegex == nil {
		return node.compileRegexValues()
	}
	return nil
}

func (node *CheckNodes) compileRegexValues() error {
	values := []string{node.Value}
	if node.Delimiter != "" {
		values = strings.Split(node.Value, node.Delimiter)
		if len(values) == 1 {
			return errors.New("REGEX check value does not contain delimiter")
		}
		node.DelimiterRegex = make(map[string]*regexp.Regex, len(values))
	}
	for _, value := range values {
		if value == "" {
			return errors.New("REGEX check value cannot be empty")
		}
		if hasFromRawPrefix(value) {
			continue
		}
		compiled, err := regexp.Compile(value)
		if err != nil {
			return fmt.Errorf("invalid regex pattern %q: %w", value, err)
		}
		if node.DelimiterRegex != nil {
			node.DelimiterRegex[value] = compiled
		} else {
			node.Regex = compiled
		}
	}
	return nil
}

// Legacy ParseRulesetFromByte has been removed - use ParseRuleset + RulesetBuild instead
func sortCheckNodes(checkNodes []CheckNodes) []CheckNodes {
	sortedIndex := 0
	sorted := make([]CheckNodes, len(checkNodes))

	tier1 := make([]int, 0)
	tier2 := make([]int, 0)
	tier3 := make([]int, 0)
	tier4 := make([]int, 0)

	for i, v := range checkNodes {
		if v.Type == "ISNULL" || v.Type == "NOTNULL" {
			tier1 = append(tier1, i)
		} else if v.Type == "REGEX" {
			tier3 = append(tier3, i)
		} else if v.Type == "PLUGIN" {
			tier4 = append(tier4, i)
		} else {
			tier2 = append(tier2, i)
		}
	}

	for _, i := range tier1 {
		sorted[sortedIndex] = checkNodes[i]
		sortedIndex = sortedIndex + 1
	}

	for _, i := range tier2 {
		sorted[sortedIndex] = checkNodes[i]
		sortedIndex = sortedIndex + 1
	}

	for _, i := range tier3 {
		sorted[sortedIndex] = checkNodes[i]
		sortedIndex = sortedIndex + 1
	}

	for _, i := range tier4 {
		sorted[sortedIndex] = checkNodes[i]
		sortedIndex = sortedIndex + 1
	}

	return sorted
}
