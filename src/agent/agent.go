package agent

import (
	"AgentSmith-HUB/common"
	"AgentSmith-HUB/logger"
	"AgentSmith-HUB/skill"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/santhosh-tekuri/jsonschema/v6"
	"gopkg.in/yaml.v3"
)

// SkillResolver is a callback that resolves a skill ID to its implementation.
// Registered by the project package at init time to avoid circular imports.
var SkillResolver func(id string) (*skill.Skill, bool)

// RegisterSkillResolver sets the function used to look up skill components by ID.
func RegisterSkillResolver(fn func(id string) (*skill.Skill, bool)) {
	SkillResolver = fn
}

type AgentConfig struct {
	Model       string  `yaml:"model"`
	Temperature float64 `yaml:"temperature"`
	MaxTokens   int     `yaml:"max_tokens"`
	// TokenLimitParam selects which chat-completions field carries MaxTokens.
	// YAML: token_limit_param
	//   - omitted                     : max_completion_tokens for GPT-6, max_tokens otherwise
	//   - "max_tokens"                 : classic OpenAI-compatible APIs
	//   - "max_completion_tokens"      : OpenAI reasoning models and other supported models
	//   - "auto"                      : pick from model name heuristics
	TokenLimitParam string           `yaml:"token_limit_param"`
	SystemPrompt    string           `yaml:"system_prompt"`
	Skills          []string         `yaml:"skills"`
	Tools           interface{}      `yaml:"tools"` // "all" or []string
	MaxRounds       int              `yaml:"max_rounds"`
	Timeout         string           `yaml:"timeout"`
	Concurrency     concurrencyLimit `yaml:"concurrency,omitempty" json:"concurrency"`

	WritableRulesets   *[]string        `yaml:"writable_rulesets,omitempty"`
	AllowAutoApply     *bool            `yaml:"allow_auto_apply,omitempty"`
	ForceFinal         *bool            `yaml:"force_final,omitempty"`
	ToolTimeout        string           `yaml:"tool_timeout,omitempty"`
	ToolConcurrency    concurrencyLimit `yaml:"tool_concurrency,omitempty"`
	ReadOnlyTools      []string         `yaml:"read_only_tools,omitempty"`
	MaxToolResultBytes int              `yaml:"max_tool_result_bytes,omitempty"`
	MaxContextBytes    int              `yaml:"max_context_bytes,omitempty"`
	MaxTotalTokens     int              `yaml:"max_total_tokens,omitempty"`
	MaxRetries         *int             `yaml:"max_retries,omitempty"`
	OutputSchema       map[string]any   `yaml:"output_schema,omitempty"`

	// Reasoning / thinking configuration for models that support it (e.g. kimi-k2.5).
	// reasoning_mode:
	//   - "disabled" (default): never send provider-specific reasoning params
	//   - "enabled"           : always send reasoning params for supported models
	//   - "auto"              : enable reasoning based on model name heuristics
	ReasoningMode         string `yaml:"reasoning_mode"`
	ReasoningBudgetTokens int    `yaml:"reasoning_budget_tokens"`

	// MemoryNotes stores summarized human feedback and long-term guidance.
	// YAML: prefer a sequence of strings; legacy multi-line scalar is still supported.
	MemoryNotes MemoryNotes `yaml:"memory_notes,omitempty" json:"memory_notes,omitempty"`

	RawConfig string `yaml:"-"`
	Path      string `yaml:"-"`
}

type concurrencyLimit int

func (n *concurrencyLimit) UnmarshalYAML(node *yaml.Node) error {
	var value int
	if node.ShortTag() != "!!int" || node.Decode(&value) != nil || value < 1 {
		return fmt.Errorf("concurrency must be a positive integer")
	}
	*n = concurrencyLimit(value)
	return nil
}

type Agent struct {
	testPipeline    *common.TestPipeline
	testing         bool
	Id              string        `json:"id"`
	Status          common.Status `json:"status"`
	StatusChangedAt *time.Time    `json:"status_changed_at,omitempty"`
	Err             error         `json:"-"`
	Config          *AgentConfig  `json:"config"`
	Path            string        `json:"path"`

	UpStream     map[string]*chan map[string]interface{} `json:"-"`
	DownStream   map[string]*chan map[string]interface{} `json:"-"`
	downstreamMu sync.RWMutex

	work     common.PipelineWork
	stopChan chan struct{}
	wg       sync.WaitGroup

	skills           map[string]*SkillAdapter
	toolDefs         []ToolDefinition
	outputSchema     *jsonschema.Schema
	toolSlots        chan struct{}
	processTotal     uint64
	processLatencyNs uint64 // cumulative nanoseconds for processed messages (for avg latency)
	inFlight         atomic.Int64
	runningTasks     int64
	activeSeq        uint64
	activeMu         sync.Mutex
	activeCancels    map[uint64]func()
	// lastReportedTotal is used for incremental statistics collection (QPS / MSG/D)
	lastReportedTotal uint64
	sampler           *common.Sampler
	RawConfig         string `json:"-"`

	ProjectID           string `json:"project_id,omitempty"`
	ProjectNodeSequence string `json:"project_node_sequence,omitempty"`
}

func NewAgent(filePath, raw, id string) (*Agent, error) {
	cfg, schema, err := parseConfig(filePath, raw)
	if err != nil {
		return nil, err
	}
	a := &Agent{
		Id:           id,
		Status:       common.StatusStopped,
		Config:       cfg,
		outputSchema: schema,
		Path:         filePath,
		UpStream:     make(map[string]*chan map[string]interface{}),
		DownStream:   make(map[string]*chan map[string]interface{}),
		skills:       make(map[string]*SkillAdapter),
		RawConfig:    cfg.RawConfig,
	}

	if err := a.resolveSkills(); err != nil {
		return nil, fmt.Errorf("resolve skills: %w", err)
	}

	a.initTools()

	return a, nil
}

// NewFromExisting creates a new Agent instance from an existing one for a given PNS.
func NewFromExisting(existing *Agent, pns string) (*Agent, error) {
	if existing == nil {
		return nil, fmt.Errorf("existing agent is nil")
	}

	if err := Verify(existing.Path, existing.RawConfig); err != nil {
		return nil, err
	}

	cfg, err := cloneAgentConfig(existing.Config)
	if err != nil {
		return nil, fmt.Errorf("clone agent config: %w", err)
	}

	a := &Agent{
		Id:                  existing.Id,
		Status:              common.StatusStopped,
		Config:              cfg,
		outputSchema:        existing.outputSchema,
		Path:                existing.Path,
		UpStream:            make(map[string]*chan map[string]interface{}),
		DownStream:          make(map[string]*chan map[string]interface{}),
		skills:              make(map[string]*SkillAdapter),
		RawConfig:           existing.RawConfig,
		ProjectNodeSequence: pns,
	}

	if err := a.resolveSkills(); err != nil {
		return nil, fmt.Errorf("resolve skills: %w", err)
	}

	a.initTools()

	return a, nil
}

func cloneAgentConfig(cfg *AgentConfig) (*AgentConfig, error) {
	if cfg == nil {
		return nil, fmt.Errorf("agent config is nil")
	}

	data, err := yaml.Marshal(cfg)
	if err != nil {
		return nil, err
	}

	var cloned AgentConfig
	if err := yaml.Unmarshal(data, &cloned); err != nil {
		return nil, err
	}
	cloned.RawConfig = cfg.RawConfig
	cloned.Path = cfg.Path
	applyDefaults(&cloned)
	return &cloned, nil
}

// ParseSkillIDsFromRaw parses agent raw YAML and returns the skill ID list (for reference checks).
func ParseSkillIDsFromRaw(raw string) ([]string, error) {
	var cfg struct {
		Skills []string `yaml:"skills"`
	}
	if err := yaml.Unmarshal([]byte(raw), &cfg); err != nil {
		return nil, err
	}
	return cfg.Skills, nil
}

func Verify(filePath, raw string) error {
	_, _, err := parseConfig(filePath, raw)
	return err
}

func parseConfig(filePath, raw string) (*AgentConfig, *jsonschema.Schema, error) {
	data, err := loadConfig(filePath, raw)
	if err != nil {
		return nil, nil, err
	}
	var cfg AgentConfig
	if err := yaml.Unmarshal([]byte(data), &cfg); err != nil {
		return nil, nil, fmt.Errorf("invalid YAML: %w", err)
	}
	if cfg.ToolConcurrency > 32 {
		return nil, nil, fmt.Errorf("tool_concurrency must be between 1 and 32")
	}
	cfg.RawConfig, cfg.Path = data, filePath
	applyDefaults(&cfg)
	if strings.TrimSpace(cfg.SystemPrompt) == "" {
		return nil, nil, fmt.Errorf("system_prompt is required")
	}
	if SkillResolver != nil {
		for _, sk := range cfg.Skills {
			if _, ok := SkillResolver(sk); !ok {
				return nil, nil, fmt.Errorf("unknown skill: %s", sk)
			}
		}
	}
	for field, value := range map[string]string{"timeout": cfg.Timeout, "tool_timeout": cfg.ToolTimeout} {
		if value == "" {
			continue
		}
		if d, err := time.ParseDuration(value); err != nil || d <= 0 {
			return nil, nil, fmt.Errorf("invalid %s: expected a positive duration", field)
		}
	}
	if cfg.MaxTokens < 1 {
		return nil, nil, fmt.Errorf("max_tokens must be positive")
	}
	if cfg.MaxRounds < 1 {
		return nil, nil, fmt.Errorf("max_rounds must be positive")
	}
	if int(cfg.Concurrency) > math.MaxInt/int(cfg.ToolConcurrency) {
		return nil, nil, fmt.Errorf("concurrency * tool_concurrency is too large")
	}
	if *cfg.MaxRetries < 0 || *cfg.MaxRetries > 3 {
		return nil, nil, fmt.Errorf("max_retries must be between 0 and 3")
	}
	for field, n := range map[string]int{"max_tool_result_bytes": cfg.MaxToolResultBytes, "max_context_bytes": cfg.MaxContextBytes, "max_total_tokens": cfg.MaxTotalTokens} {
		if n < 0 {
			return nil, nil, fmt.Errorf("%s must be non-negative", field)
		}
	}
	if cfg.WritableRulesets != nil {
		for _, id := range *cfg.WritableRulesets {
			if id == "" || id != strings.TrimSpace(id) {
				return nil, nil, fmt.Errorf("invalid writable_rulesets entry %q", id)
			}
		}
	}
	for _, name := range cfg.ReadOnlyTools {
		switch name {
		case "", "addRule", "suppress", "suppressOnce":
			return nil, nil, fmt.Errorf("invalid read_only_tools entry %q", name)
		}
	}
	var schema *jsonschema.Schema
	if cfg.OutputSchema != nil {
		if typ, ok := cfg.OutputSchema["type"].(string); ok && typ != "object" {
			return nil, nil, fmt.Errorf("output_schema must describe a JSON object")
		}
		if _, err := json.Marshal(cfg.OutputSchema); err != nil {
			return nil, nil, fmt.Errorf("output_schema must be JSON-compatible: %w", err)
		}
		compiler := jsonschema.NewCompiler()
		// A config must never cause the compiler to read another file or URL.
		compiler.UseLoader(jsonschema.SchemeURLLoader{})
		const uri = "urn:hub:agent-output"
		if err := compiler.AddResource(uri, cfg.OutputSchema); err != nil {
			return nil, nil, fmt.Errorf("output_schema: %w", err)
		}
		schema, err = compiler.Compile(uri)
		if err != nil {
			return nil, nil, fmt.Errorf("output_schema: %w", err)
		}
	}
	return &cfg, schema, nil
}

func (a *Agent) SetStatus(status common.Status, err error) {
	a.Err = err
	a.Status = status
	t := time.Now()
	a.StatusChangedAt = &t
}

type downstreamTarget struct {
	id string
	ch *chan map[string]interface{}
}

func (a *Agent) downstreamSnapshot() []downstreamTarget {
	a.downstreamMu.RLock()
	defer a.downstreamMu.RUnlock()

	if len(a.DownStream) == 0 {
		return nil
	}

	targets := make([]downstreamTarget, 0, len(a.DownStream))
	for id, ch := range a.DownStream {
		if ch != nil {
			targets = append(targets, downstreamTarget{id: id, ch: ch})
		}
	}

	return targets
}

func (a *Agent) CopyDownstream() map[string]*chan map[string]interface{} {
	a.downstreamMu.RLock()
	defer a.downstreamMu.RUnlock()

	return common.CloneMap(a.DownStream)
}

func (a *Agent) SetDownstream(downstreamID string, ch *chan map[string]interface{}) {
	a.downstreamMu.Lock()
	defer a.downstreamMu.Unlock()

	if a.DownStream == nil {
		a.DownStream = make(map[string]*chan map[string]interface{})
	}
	a.DownStream[downstreamID] = ch
}

func (a *Agent) DeleteDownstream(downstreamID string) {
	a.downstreamMu.Lock()
	defer a.downstreamMu.Unlock()

	delete(a.DownStream, downstreamID)
}

func (a *Agent) ResetDownstream() {
	a.downstreamMu.Lock()
	defer a.downstreamMu.Unlock()

	a.DownStream = make(map[string]*chan map[string]interface{})
}

func (a *Agent) forwardDownstream(stop <-chan struct{}, msg map[string]interface{}) {
	for _, target := range a.downstreamSnapshot() {
		if !a.sendDownstream(stop, target, msg) {
			return
		}
	}
}

func (a *Agent) sendDownstream(stop <-chan struct{}, target downstreamTarget, msg map[string]interface{}) (active bool) {
	sent := false
	if a.testPipeline != nil {
		a.testPipeline.Add()
		defer func() {
			if !sent {
				a.testPipeline.Done()
			}
		}()
	}
	defer func() {
		if err := recover(); err != nil {
			logger.Error("Agent downstream send failed", "agent", a.Id, "downstream", target.id, "error", err)
			active = true
		}
	}()
	select {
	case <-stop:
		return false
	case *target.ch <- msg:
		sent = true
		return true
	}
}

func (a *Agent) hasRuntimeState() bool {
	return a.stopChan != nil
}

func (a *Agent) resetToStoppedForRestart() {
	if a.stopChan != nil {
		select {
		case <-a.stopChan:
		default:
			close(a.stopChan)
		}
		a.stopChan = nil
	}
	a.Err = nil
	a.Status = common.StatusStopped
}

func (a *Agent) reconcileBeforeStart() error {
	switch a.Status {
	case common.StatusRunning:
		if a.hasRuntimeState() {
			return nil
		}
		logger.Error("Agent marked running without active runtime; resetting before start", "id", a.Id)
		a.resetToStoppedForRestart()
	case common.StatusStarting, common.StatusStopping, common.StatusError:
		logger.Info("Reconciling agent runtime before start", "id", a.Id, "status", a.Status)
		if err := a.Stop(); err != nil {
			return fmt.Errorf("previous agent runtime is still stopping: %w", err)
		}
	case common.StatusStopped:
		if a.hasRuntimeState() {
			logger.Info("Agent has stale runtime state while stopped; cleaning up before start", "id", a.Id)
			a.resetToStoppedForRestart()
		}
	default:
		return fmt.Errorf("agent %s is not startable (status: %s)", a.Id, a.Status)
	}

	return nil
}

func (a *Agent) GetProcessTotal() uint64 {
	return atomic.LoadUint64(&a.processTotal)
}

// GetAvgLatencyMs returns average processing latency in milliseconds (0 if no messages processed).
func (a *Agent) GetAvgLatencyMs() float64 {
	total := atomic.LoadUint64(&a.processTotal)
	if total == 0 {
		return 0
	}
	ns := atomic.LoadUint64(&a.processLatencyNs)
	return float64(ns) / float64(total) / 1e6
}

func (a *Agent) GetRunningTaskCount() int64 {
	return max(a.inFlight.Load(), atomic.LoadInt64(&a.runningTasks))
}

// GetIncrementAndUpdate returns the increment in processed messages since last call
// and updates the baseline. This mirrors the behavior of Input/Output/Ruleset
// components so that the daily stats manager can treat agents uniformly.
func (a *Agent) GetIncrementAndUpdate() uint64 {
	current := atomic.LoadUint64(&a.processTotal)
	last := atomic.LoadUint64(&a.lastReportedTotal)

	// Use CAS to atomically update lastReportedTotal
	// If CAS fails, we simply return 0 - one missed stat collection is not critical
	if atomic.CompareAndSwapUint64(&a.lastReportedTotal, last, current) {
		return current - last
	}
	return 0
}

func (a *Agent) resolveSkills() error {
	if SkillResolver == nil {
		if len(a.Config.Skills) > 0 {
			return fmt.Errorf("skill resolver not registered, cannot resolve skills")
		}
		return nil
	}

	for _, skillID := range a.Config.Skills {
		sk, ok := SkillResolver(skillID)
		if !ok {
			return fmt.Errorf("skill not found: %s", skillID)
		}
		impl := sk.Impl()
		if impl == nil {
			return fmt.Errorf("skill %s has no implementation", skillID)
		}
		a.skills[skillID] = newSkillAdapter(impl)
	}
	return nil
}

func loadConfig(filePath, raw string) (string, error) {
	if raw != "" {
		return raw, nil
	}
	if filePath == "" {
		return "", fmt.Errorf("no config source: both path and raw are empty")
	}
	data, err := readFile(filePath)
	if err != nil {
		return "", fmt.Errorf("read agent config %s: %w", filePath, err)
	}
	return string(data), nil
}

func readFile(path string) ([]byte, error) {
	return os.ReadFile(path)
}

func applyDefaults(cfg *AgentConfig) {
	if cfg.ToolConcurrency == 0 {
		cfg.ToolConcurrency = 1
	}
	if cfg.MaxRetries == nil {
		cfg.MaxRetries = new(1)
	}
	if cfg.ForceFinal == nil {
		cfg.ForceFinal = new(true)
	}
	if cfg.MaxTokens == 0 {
		cfg.MaxTokens = 4096
	}
	if cfg.MaxRounds == 0 {
		cfg.MaxRounds = 5
	}
	if cfg.Concurrency == 0 {
		cfg.Concurrency = 1
	}
	if strings.TrimSpace(cfg.Timeout) == "" {
		cfg.Timeout = "60s"
	}

	cfg.TokenLimitParam = strings.ToLower(strings.TrimSpace(cfg.TokenLimitParam))
	switch cfg.TokenLimitParam {
	case "", "max_tokens", "max_completion_tokens", "auto":
	default:
		cfg.TokenLimitParam = "max_tokens"
	}

	// Normalize reasoning mode; default to "disabled" for safety if empty.
	cfg.ReasoningMode = strings.ToLower(strings.TrimSpace(cfg.ReasoningMode))
	if cfg.ReasoningMode == "" {
		cfg.ReasoningMode = "disabled"
	}
}

func (a *Agent) initTools() {
	a.toolDefs = buildPluginToolDefinitions(a.Config)
	// A legacy call keeps its slot until it returns, even if the event times out.
	a.toolSlots = make(chan struct{}, int(a.Config.Concurrency*a.Config.ToolConcurrency))
}

func (a *Agent) buildAllToolDefinitions() []ToolDefinition {
	var defs []ToolDefinition

	for skillID, sk := range a.skills {
		for _, fn := range sk.Functions() {
			def := fn
			def.Function.Name = "skill__" + skillID + "__" + fn.Function.Name
			defs = append(defs, def)
		}
	}

	defs = append(defs, a.toolDefs...)

	return defs
}

func jsonError(msg string) string {
	data, _ := json.Marshal(map[string]string{"error": msg})
	return string(data)
}

func (a *Agent) executeFunctionCall(ctx context.Context, call ToolCall, runID string) (string, error) {
	name := call.Function.Name
	rawArgs := call.Function.Arguments
	var args map[string]any
	if strings.TrimSpace(rawArgs) == "" {
		rawArgs = "{}"
	}
	if err := json.Unmarshal([]byte(rawArgs), &args); err != nil || args == nil {
		return "", fmt.Errorf("invalid tool arguments: expected a JSON object")
	}
	kind := toolKindFromName(name)
	log := logger.GetAgentLogger().With(
		"agent", a.Id, "project", a.ProjectID, "project_node_sequence", a.ProjectNodeSequence,
		"run_id", runID, "kind", kind, "tool", name, "tool_call_id", call.ID,
		"args", truncateForLog(rawArgs),
	)
	start := time.Now()
	var result string
	var err error
	switch kind {
	case "skill":
		qualified := strings.TrimPrefix(name, "skill__")
		sep := strings.LastIndex(qualified, "__")
		if sep <= 0 {
			return "", fmt.Errorf("invalid skill name %q", name)
		}
		skillID, funcName := qualified[:sep], qualified[sep+2:]
		log = log.With("skill", skillID, "function", funcName)
		log.Info("Agent tool call start")
		if sk := a.skills[skillID]; sk != nil {
			result, err = sk.Execute(funcName, args)
		} else {
			err = fmt.Errorf("skill not found")
		}
	case "plugin":
		pluginName := strings.TrimPrefix(name, "tool_")
		log = log.With("plugin", pluginName)
		log.Info("Agent tool call start")
		result, err = a.invokePlugin(ctx, pluginName, args)
	default:
		err = fmt.Errorf("unknown function")
	}
	durationMS := time.Since(start).Milliseconds()
	if err != nil {
		log.Error("Agent tool call failed", "error", err, "duration_ms", durationMS)
		return "", err
	}
	log.Info("Agent tool call success", "duration_ms", durationMS, "result", truncateForLog(result))
	return result, nil
}

const maxToolLogPayloadLen = 2048

// truncateForLog limits long argument / result payloads so logs remain readable.
func truncateForLog(s string) string {
	if len(s) <= maxToolLogPayloadLen {
		return s
	}
	return s[:maxToolLogPayloadLen] + fmt.Sprintf("... (truncated, %d bytes total)", len(s))
}

// SetTestPipeline attaches private accounting before a test agent starts.
func (a *Agent) SetTestPipeline(pipeline *common.TestPipeline) {
	a.testPipeline = pipeline
}
