package project

import (
	"AgentSmith-HUB/agent"
	"AgentSmith-HUB/common"
	"AgentSmith-HUB/input"
	"AgentSmith-HUB/logger"
	"AgentSmith-HUB/output"
	"AgentSmith-HUB/rules_engine"
	"AgentSmith-HUB/skill"
	"fmt"
	"maps"
	"strings"
	"sync"
	"time"
)

type FlowNode struct {
	FromPNS  string
	ToPNS    string
	Content  string
	FromType string
	ToType   string
	FromID   string
	ToID     string
	FromInit bool
	ToInit   bool
}

type GlobalProjectInfo struct {
	Projects map[string]*Project
	Inputs   map[string]*input.Input
	Outputs  map[string]*output.Output
	Rulesets map[string]*rules_engine.Ruleset
	Agents   map[string]*agent.Agent
	Skills   map[string]*skill.Skill

	PNSOutputs  map[string]*output.Output
	PNSRulesets map[string]*rules_engine.Ruleset
	PNSAgents   map[string]*agent.Agent

	ProjectsNew map[string]string
	InputsNew   map[string]string
	OutputsNew  map[string]string
	RulesetsNew map[string]string
	AgentsNew   map[string]string
	SkillsNew   map[string]string
}

// CalculateRefCount dynamically calculates how many running projects are using the given PNS
// excludeProjectID allows excluding a specific project from the count (useful during stopping)
func CalculateRefCount(pns string, excludeProjectID ...string) int {
	common.GlobalMu.RLock()
	defer common.GlobalMu.RUnlock()

	return CalculateRefCountUnsafe(pns, excludeProjectID...)
}

// CalculateRefCountUnsafe performs the same calculation as CalculateRefCount but without acquiring locks
// This version should only be called when the caller already holds the appropriate locks
func CalculateRefCountUnsafe(pns string, excludeProjectID ...string) int {
	var excludeID string
	if len(excludeProjectID) > 0 {
		excludeID = excludeProjectID[0]
	}

	count := 0
	for projectID, proj := range GlobalProject.Projects {
		// Skip excluded project
		if projectID == excludeID {
			continue
		}

		// Only count running projects
		if proj.GetStatus() != common.StatusRunning {
			continue
		}

		for _, node := range proj.FlowNodes {
			if node.FromPNS == pns || node.ToPNS == pns {
				count++
				break // Each project should only be counted once per PNS
			}
		}
	}
	return count
}

// GetRefCount is kept for backward compatibility, now uses dynamic calculation
func GetRefCount(id string) int {
	return CalculateRefCount(id)
}

// CalculateEdgeRefCount returns the number of other running projects that use
// the same directed PNS edge.
func CalculateEdgeRefCount(fromPNS, toPNS, excludeProjectID string) int {
	common.GlobalMu.RLock()
	defer common.GlobalMu.RUnlock()

	count := 0
	for projectID, proj := range GlobalProject.Projects {
		if projectID == excludeProjectID || proj == nil || proj.GetStatus() != common.StatusRunning {
			continue
		}
		for _, node := range proj.FlowNodes {
			if node.FromPNS == fromPNS && node.ToPNS == toPNS {
				count++
				break
			}
		}
	}
	return count
}

// ProjectConfig holds the configuration for a project
type ProjectConfig struct {
	Id        string
	Content   string `yaml:"content"`
	RawConfig string
	Path      string
}

// Project represents a project
type Project struct {
	Id              string        `json:"id"`
	Status          common.Status `json:"status"`
	StatusChangedAt *time.Time    `json:"status_changed_at,omitempty"`
	Err             error         `json:"-"`
	statusMu        sync.RWMutex

	Testing            bool `json:"testing"`
	loadTestComponent  func(kind, id string) (string, error)
	privateTestRuntime bool
	testPipeline       *common.TestPipeline

	Config *ProjectConfig `json:"config"`

	FlowNodes []FlowNode
	// BackUpFlowNodes holds the applied graph and its PNS values. Runtime operations leave it unchanged.
	BackUpFlowNodes []FlowNode

	// Components - these are now treated as temporary caches during initialization/running
	// They should not be relied upon for consistency checks - use the dynamic getters instead
	Inputs   map[string]*input.Input          `json:"-"`
	Outputs  map[string]*output.Output        `json:"-"`
	Rulesets map[string]*rules_engine.Ruleset `json:"-"`
	Agents   map[string]*agent.Agent          `json:"-"`

	// Data flow
	MsgChannels map[string]*chan map[string]interface{} `json:"-"` // Channels for message passing between components

	// Serializes restarts across stop, the cooldown and startup retries.
	restartMu       sync.Mutex
	lastRestartTime time.Time

	// Stop signal for graceful shutdown coordination
	stopChan chan struct{} `json:"-"`
	stopOnce sync.Once     `json:"-"`
	// cleanupMu serialises concurrent cleanup() calls that can arise when Stop()
	// times out and returns while its background goroutine is still executing
	// stopComponentsInternal (which also calls cleanup at the end).  The mutex
	// turns the second call into a cheap no-op once the first has cleared all
	// maps and channels.
	cleanupMu sync.Mutex `json:"-"`

	// runtimeMu guards the runtime component maps above. initComponents and
	// cleanup replace those maps while HTTP handlers list components, so every
	// access outside the project lifecycle lock must go through the helpers
	// below instead of touching the maps directly.
	runtimeMu sync.RWMutex `json:"-"`
}

// atomicStatusTransition performs the check and the transition under the same
// lock. Reading p.Status without statusMu (as this used to do) let a concurrent
// Stop/Start observe a stale value and act on a state that no longer exists.
func (p *Project) atomicStatusTransition(allowedFrom []common.Status, newStatus common.Status) bool {
	p.statusMu.Lock()

	allowed := false
	for _, candidate := range allowedFrom {
		if p.Status == candidate {
			allowed = true
			break
		}
	}
	if !allowed {
		p.statusMu.Unlock()
		return false
	}

	p.Status = newStatus
	t := time.Now()
	p.StatusChangedAt = &t
	p.statusMu.Unlock()

	if !p.Testing {
		updateProjectStatusRedis(p.Id, newStatus, t)
	}
	return true
}

// ProjectMetrics holds runtime metrics for the project
type ProjectMetrics struct {
	InputQPS  map[string]uint64
	OutputQPS map[string]uint64
	mu        sync.RWMutex
}

// ProjectNode interface
type ProjectNode interface {
	Start() error
	Stop() error
}

// ===== Thread-safe accessor functions for GlobalProject =====

// ===== Runtime component map helpers =====
//
// initComponents and cleanup replace the runtime component maps wholesale.
// HTTP list endpoints and stats collection read them from unrelated goroutines,
// so every access outside the project lifecycle lock goes through these
// helpers. Touching the maps directly races with the replacement and can trip
// Go's "concurrent map read and map write" fatal error, which no recover can
// intercept.

func (p *Project) storeRuntimeInput(pns string, component *input.Input) {
	p.runtimeMu.Lock()
	defer p.runtimeMu.Unlock()
	if p.Inputs == nil {
		p.Inputs = make(map[string]*input.Input)
	}
	p.Inputs[pns] = component
}

func (p *Project) storeRuntimeOutput(pns string, component *output.Output) {
	p.runtimeMu.Lock()
	defer p.runtimeMu.Unlock()
	if p.Outputs == nil {
		p.Outputs = make(map[string]*output.Output)
	}
	p.Outputs[pns] = component
}

func (p *Project) storeRuntimeRuleset(pns string, component *rules_engine.Ruleset) {
	p.runtimeMu.Lock()
	defer p.runtimeMu.Unlock()
	if p.Rulesets == nil {
		p.Rulesets = make(map[string]*rules_engine.Ruleset)
	}
	p.Rulesets[pns] = component
}

func (p *Project) storeRuntimeAgent(pns string, component *agent.Agent) {
	p.runtimeMu.Lock()
	defer p.runtimeMu.Unlock()
	if p.Agents == nil {
		p.Agents = make(map[string]*agent.Agent)
	}
	p.Agents[pns] = component
}

func (p *Project) storeRuntimeChannel(pns string, channel *chan map[string]interface{}) {
	p.runtimeMu.Lock()
	defer p.runtimeMu.Unlock()
	if p.MsgChannels == nil {
		p.MsgChannels = make(map[string]*chan map[string]interface{})
	}
	p.MsgChannels[pns] = channel
}

func (p *Project) runtimeInput(pns string) (*input.Input, bool) {
	p.runtimeMu.RLock()
	defer p.runtimeMu.RUnlock()
	component, exists := p.Inputs[pns]
	return component, exists
}

func (p *Project) runtimeOutput(pns string) (*output.Output, bool) {
	p.runtimeMu.RLock()
	defer p.runtimeMu.RUnlock()
	component, exists := p.Outputs[pns]
	return component, exists
}

func (p *Project) runtimeRuleset(pns string) (*rules_engine.Ruleset, bool) {
	p.runtimeMu.RLock()
	defer p.runtimeMu.RUnlock()
	component, exists := p.Rulesets[pns]
	return component, exists
}

func (p *Project) runtimeAgent(pns string) (*agent.Agent, bool) {
	p.runtimeMu.RLock()
	defer p.runtimeMu.RUnlock()
	component, exists := p.Agents[pns]
	return component, exists
}

func (p *Project) runtimeInputMap() map[string]*input.Input {
	p.runtimeMu.RLock()
	defer p.runtimeMu.RUnlock()
	return maps.Clone(p.Inputs)
}

func (p *Project) runtimeOutputMap() map[string]*output.Output {
	p.runtimeMu.RLock()
	defer p.runtimeMu.RUnlock()
	return maps.Clone(p.Outputs)
}

func (p *Project) runtimeRulesetMap() map[string]*rules_engine.Ruleset {
	p.runtimeMu.RLock()
	defer p.runtimeMu.RUnlock()
	return maps.Clone(p.Rulesets)
}

func (p *Project) runtimeAgentMap() map[string]*agent.Agent {
	p.runtimeMu.RLock()
	defer p.runtimeMu.RUnlock()
	return maps.Clone(p.Agents)
}

func (p *Project) runtimeChannelMap() map[string]*chan map[string]interface{} {
	p.runtimeMu.RLock()
	defer p.runtimeMu.RUnlock()
	return maps.Clone(p.MsgChannels)
}

func (p *Project) runtimeChannel(pns string) (*chan map[string]interface{}, bool) {
	p.runtimeMu.RLock()
	defer p.runtimeMu.RUnlock()
	channel, exists := p.MsgChannels[pns]
	return channel, exists
}

// RuntimeComponentIDs returns the PNS keys of the currently bound runtime
// components. It is the only safe way for callers outside the lifecycle lock
// to enumerate a project's runtime graph.
func (p *Project) RuntimeComponentIDs() (inputs, outputs, rulesets []string) {
	p.runtimeMu.RLock()
	defer p.runtimeMu.RUnlock()

	inputs = make([]string, 0, len(p.Inputs))
	for pns := range p.Inputs {
		inputs = append(inputs, pns)
	}
	outputs = make([]string, 0, len(p.Outputs))
	for pns := range p.Outputs {
		outputs = append(outputs, pns)
	}
	rulesets = make([]string, 0, len(p.Rulesets))
	for pns := range p.Rulesets {
		rulesets = append(rulesets, pns)
	}
	return inputs, outputs, rulesets
}

// RuntimeHasComponent reports whether the project currently binds the given
// runtime component PNS.
func (p *Project) RuntimeHasComponent(componentType, pns string) bool {
	p.runtimeMu.RLock()
	defer p.runtimeMu.RUnlock()

	switch componentType {
	case "input":
		_, exists := p.Inputs[pns]
		return exists
	case "output":
		_, exists := p.Outputs[pns]
		return exists
	case "ruleset":
		_, exists := p.Rulesets[pns]
		return exists
	case "agent":
		_, exists := p.Agents[pns]
		return exists
	default:
		return false
	}
}

// resetRuntimeMaps drops every runtime binding. It replaces the maps rather
// than clearing them so snapshots handed to readers stay valid.
func (p *Project) resetRuntimeMaps() {
	p.runtimeMu.Lock()
	defer p.runtimeMu.Unlock()

	p.Inputs = make(map[string]*input.Input)
	p.Outputs = make(map[string]*output.Output)
	p.Rulesets = make(map[string]*rules_engine.Ruleset)
	p.Agents = make(map[string]*agent.Agent)
	p.MsgChannels = make(map[string]*chan map[string]interface{}, 0)
}

// Project dynamic component accessors - these replace the removed project-level component maps
// GetProjectInputs returns all inputs used by this project, dynamically calculated from FlowNodes
func (p *Project) GetProjectInputs() map[string]*input.Input {
	if p.privateTestRuntime {
		return p.runtimeInputMap()
	}
	inputs := make(map[string]*input.Input)
	boundInputs := p.runtimeInputMap()

	for _, node := range p.FlowNodes {
		if node.FromType == "INPUT" && node.FromInit {
			var inp *input.Input
			if boundInput, exists := boundInputs[node.FromPNS]; exists {
				inp = boundInput
			}
			if inp == nil && p.Testing {
				// In testing mode, prioritize test-specific instances
				// First try to get test instance with TEST_ prefix
				if testInp, exists := GetInput("TEST_" + node.FromPNS); exists {
					inp = testInp
				} else if testInp, exists := GetInput(node.FromPNS); exists {
					// Fallback: check if the PNS itself is a test instance
					inp = testInp
				}
			} else if inp == nil {
				// Production mode: get original input component
				if originalInp, exists := GetInput(node.FromID); exists {
					inp = originalInp
				}
			}
			if inp != nil {
				inputs[node.FromPNS] = inp
			}
		}
	}
	return inputs
}

// GetProjectOutputs returns all outputs used by this project, dynamically calculated from FlowNodes
func (p *Project) GetProjectOutputs() map[string]*output.Output {
	if p.privateTestRuntime {
		return p.runtimeOutputMap()
	}
	outputs := make(map[string]*output.Output)
	boundOutputs := p.runtimeOutputMap()

	for _, node := range p.FlowNodes {
		if node.ToType == "OUTPUT" && node.ToInit {
			var out *output.Output
			if boundOutput, exists := boundOutputs[node.ToPNS]; exists {
				out = boundOutput
			}
			if out == nil && p.Testing {
				// In testing mode, prioritize test-specific instances
				// First try to get test instance from PNS (testing outputs are stored with their PNS)
				if testOut, exists := GetPNSOutput(node.ToPNS); exists {
					out = testOut
				} else if testOut, exists := GetOutput("TEST_" + node.ToPNS); exists {
					// Fallback: check for TEST_ prefixed output
					out = testOut
				}
			} else if out == nil {
				// Production mode: get from PNS first, then original
				if pnsOut, exists := GetPNSOutput(node.ToPNS); exists {
					out = pnsOut
				} else if originalOut, exists := GetOutput(node.ToID); exists {
					out = originalOut
				}
			}
			if out != nil {
				outputs[node.ToPNS] = out
			}
		}
	}
	return outputs
}

// GetProjectRulesets returns all rulesets used by this project, dynamically calculated from FlowNodes
func (p *Project) GetProjectRulesets() map[string]*rules_engine.Ruleset {
	if p.privateTestRuntime {
		return p.runtimeRulesetMap()
	}
	rulesets := make(map[string]*rules_engine.Ruleset)

	for _, node := range p.FlowNodes {
		if node.ToType == "RULESET" && node.ToInit {
			if rs, exists := GetPNSRuleset(node.ToPNS); exists {
				rulesets[node.ToPNS] = rs
			}
		}
		if node.FromType == "RULESET" && node.FromInit {
			if rs, exists := GetPNSRuleset(node.FromPNS); exists {
				rulesets[node.FromPNS] = rs
			}
		}
	}
	return rulesets
}

// GetProjectRulesetsUnsafe returns all rulesets used by this project without acquiring locks
// This version should only be called when the caller already holds the appropriate locks
func (p *Project) GetProjectRulesetsUnsafe() map[string]*rules_engine.Ruleset {
	rulesets := make(map[string]*rules_engine.Ruleset)

	for _, node := range p.FlowNodes {
		if node.ToType == "RULESET" && node.ToInit {
			if rs, exists := GlobalProject.PNSRulesets[node.ToPNS]; exists {
				rulesets[node.ToPNS] = rs
			}
		}
		if node.FromType == "RULESET" && node.FromInit {
			if rs, exists := GlobalProject.PNSRulesets[node.FromPNS]; exists {
				rulesets[node.FromPNS] = rs
			}
		}
	}
	return rulesets
}

// GetProjectInputsUnsafe returns all inputs used by this project without acquiring locks
func (p *Project) GetProjectInputsUnsafe() map[string]*input.Input {
	inputs := make(map[string]*input.Input)

	for _, node := range p.FlowNodes {
		if node.FromType == "INPUT" && node.FromInit {
			var inp *input.Input
			if boundInput, exists := p.runtimeInput(node.FromPNS); exists {
				inp = boundInput
			}
			if inp == nil && p.Testing {
				// In testing mode, prioritize test-specific instances
				if testInp, exists := GlobalProject.Inputs["TEST_"+node.FromPNS]; exists {
					inp = testInp
				} else if testInp, exists := GlobalProject.Inputs[node.FromPNS]; exists {
					inp = testInp
				}
			} else if inp == nil {
				// Production mode: get original input component
				if originalInp, exists := GlobalProject.Inputs[node.FromID]; exists {
					inp = originalInp
				}
			}
			if inp != nil {
				inputs[node.FromPNS] = inp
			}
		}
	}
	return inputs
}

// GetProjectOutputsUnsafe returns all outputs used by this project without acquiring locks
func (p *Project) GetProjectOutputsUnsafe() map[string]*output.Output {
	outputs := make(map[string]*output.Output)

	for _, node := range p.FlowNodes {
		if node.ToType == "OUTPUT" && node.ToInit {
			var out *output.Output
			if boundOutput, exists := p.runtimeOutput(node.ToPNS); exists {
				out = boundOutput
			}
			if out == nil && p.Testing {
				// In testing mode, prioritize test-specific instances
				if testOut, exists := GlobalProject.PNSOutputs[node.ToPNS]; exists {
					out = testOut
				} else if testOut, exists := GlobalProject.Outputs["TEST_"+node.ToPNS]; exists {
					out = testOut
				}
			} else if out == nil {
				// Production mode: get from PNS first, then original
				if pnsOut, exists := GlobalProject.PNSOutputs[node.ToPNS]; exists {
					out = pnsOut
				} else if originalOut, exists := GlobalProject.Outputs[node.ToID]; exists {
					out = originalOut
				}
			}
			if out != nil {
				outputs[node.ToPNS] = out
			}
		}
	}
	return outputs
}

// Project accessors
func GetProject(id string) (*Project, bool) {
	common.GlobalMu.RLock()
	defer common.GlobalMu.RUnlock()
	proj, exists := GlobalProject.Projects[id]
	return proj, exists
}

func SetProject(id string, project *Project) {
	common.GlobalMu.Lock()
	defer common.GlobalMu.Unlock()
	GlobalProject.Projects[id] = project
}

func DeleteProject(id string) {
	common.GlobalMu.Lock()
	defer common.GlobalMu.Unlock()
	delete(GlobalProject.Projects, id)
}

func GetAllProjects() map[string]*Project {
	common.GlobalMu.RLock()
	defer common.GlobalMu.RUnlock()
	// Return a copy to avoid external modification
	return common.CloneMap(GlobalProject.Projects)
}

func GetProjectsCount() int {
	common.GlobalMu.RLock()
	defer common.GlobalMu.RUnlock()
	return len(GlobalProject.Projects)
}

// Input accessors
func GetInput(id string) (*input.Input, bool) {
	common.GlobalMu.RLock()
	defer common.GlobalMu.RUnlock()
	inp, exists := GlobalProject.Inputs[id]
	return inp, exists
}

func SetInput(id string, inp *input.Input) {
	common.GlobalMu.Lock()
	defer common.GlobalMu.Unlock()
	if GlobalProject.Inputs == nil {
		GlobalProject.Inputs = make(map[string]*input.Input)
	}
	GlobalProject.Inputs[id] = inp
}

func DeleteInput(id string) {
	common.GlobalMu.Lock()
	defer common.GlobalMu.Unlock()
	delete(GlobalProject.Inputs, id)
}

func GetAllInputs() map[string]*input.Input {
	common.GlobalMu.RLock()
	defer common.GlobalMu.RUnlock()
	// Return a copy to avoid external modification
	return common.CloneMap(GlobalProject.Inputs)
}

// Output accessors
func GetOutput(id string) (*output.Output, bool) {
	common.GlobalMu.RLock()
	defer common.GlobalMu.RUnlock()
	out, exists := GlobalProject.Outputs[id]
	return out, exists
}

func SetOutput(id string, out *output.Output) {
	common.GlobalMu.Lock()
	defer common.GlobalMu.Unlock()
	if GlobalProject.Outputs == nil {
		GlobalProject.Outputs = make(map[string]*output.Output)
	}
	GlobalProject.Outputs[id] = out
}

func DeleteOutput(id string) {
	common.GlobalMu.Lock()
	defer common.GlobalMu.Unlock()
	delete(GlobalProject.Outputs, id)
}

func GetAllOutputs() map[string]*output.Output {
	common.GlobalMu.RLock()
	defer common.GlobalMu.RUnlock()
	// Return a copy to avoid external modification
	return common.CloneMap(GlobalProject.Outputs)
}

// Ruleset accessors
func GetRuleset(id string) (*rules_engine.Ruleset, bool) {
	common.GlobalMu.RLock()
	defer common.GlobalMu.RUnlock()
	rs, exists := GlobalProject.Rulesets[id]
	return rs, exists
}

func SetRuleset(id string, rs *rules_engine.Ruleset) {
	common.GlobalMu.Lock()
	defer common.GlobalMu.Unlock()
	if GlobalProject.Rulesets == nil {
		GlobalProject.Rulesets = make(map[string]*rules_engine.Ruleset)
	}
	GlobalProject.Rulesets[id] = rs
}

func DeleteRuleset(id string) {
	common.GlobalMu.Lock()
	defer common.GlobalMu.Unlock()
	delete(GlobalProject.Rulesets, id)
}

func GetAllRulesets() map[string]*rules_engine.Ruleset {
	common.GlobalMu.RLock()
	defer common.GlobalMu.RUnlock()
	// Return a copy to avoid external modification
	return common.CloneMap(GlobalProject.Rulesets)
}

// PNS Output accessors
func GetPNSOutput(pns string) (*output.Output, bool) {
	common.GlobalMu.RLock()
	defer common.GlobalMu.RUnlock()
	out, exists := GlobalProject.PNSOutputs[pns]
	return out, exists
}

func SetPNSOutput(pns string, out *output.Output) {
	common.GlobalMu.Lock()
	defer common.GlobalMu.Unlock()
	if GlobalProject.PNSOutputs == nil {
		GlobalProject.PNSOutputs = make(map[string]*output.Output)
	}
	GlobalProject.PNSOutputs[pns] = out
}

func DeletePNSOutput(pns string) {
	common.GlobalMu.Lock()
	defer common.GlobalMu.Unlock()
	delete(GlobalProject.PNSOutputs, pns)
}

// PNS Ruleset accessors
func GetPNSRuleset(pns string) (*rules_engine.Ruleset, bool) {
	common.GlobalMu.RLock()
	defer common.GlobalMu.RUnlock()
	rs, exists := GlobalProject.PNSRulesets[pns]
	return rs, exists
}

func SetPNSRuleset(pns string, rs *rules_engine.Ruleset) {
	common.GlobalMu.Lock()
	defer common.GlobalMu.Unlock()
	if GlobalProject.PNSRulesets == nil {
		GlobalProject.PNSRulesets = make(map[string]*rules_engine.Ruleset)
	}
	GlobalProject.PNSRulesets[pns] = rs
}

func DeletePNSRuleset(pns string) {
	common.GlobalMu.Lock()
	defer common.GlobalMu.Unlock()
	delete(GlobalProject.PNSRulesets, pns)
}

// Agent accessors
func GetAgent(id string) (*agent.Agent, bool) {
	common.GlobalMu.RLock()
	defer common.GlobalMu.RUnlock()
	a, exists := GlobalProject.Agents[id]
	return a, exists
}

func SetAgent(id string, a *agent.Agent) {
	common.GlobalMu.Lock()
	defer common.GlobalMu.Unlock()
	if GlobalProject.Agents == nil {
		GlobalProject.Agents = make(map[string]*agent.Agent)
	}
	GlobalProject.Agents[id] = a
}

func DeleteAgent(id string) {
	common.GlobalMu.Lock()
	defer common.GlobalMu.Unlock()
	delete(GlobalProject.Agents, id)
}

func GetAllAgents() map[string]*agent.Agent {
	common.GlobalMu.RLock()
	defer common.GlobalMu.RUnlock()
	return common.CloneMap(GlobalProject.Agents)
}

func GetAgentsCount() int {
	common.GlobalMu.RLock()
	defer common.GlobalMu.RUnlock()
	return len(GlobalProject.Agents)
}

// PNS Agent accessors
func GetPNSAgent(pns string) (*agent.Agent, bool) {
	common.GlobalMu.RLock()
	defer common.GlobalMu.RUnlock()
	a, exists := GlobalProject.PNSAgents[pns]
	return a, exists
}

func SetPNSAgent(pns string, a *agent.Agent) {
	common.GlobalMu.Lock()
	defer common.GlobalMu.Unlock()
	if GlobalProject.PNSAgents == nil {
		GlobalProject.PNSAgents = make(map[string]*agent.Agent)
	}
	GlobalProject.PNSAgents[pns] = a
}

func DeletePNSAgent(pns string) {
	common.GlobalMu.Lock()
	defer common.GlobalMu.Unlock()
	delete(GlobalProject.PNSAgents, pns)
}

// Agent New accessors
func GetAgentNew(id string) (string, bool) {
	common.GlobalMu.RLock()
	defer common.GlobalMu.RUnlock()
	content, exists := GlobalProject.AgentsNew[id]
	return content, exists
}

func SetAgentNew(id string, content string) {
	common.GlobalMu.Lock()
	defer common.GlobalMu.Unlock()
	if GlobalProject.AgentsNew == nil {
		GlobalProject.AgentsNew = make(map[string]string)
	}
	GlobalProject.AgentsNew[id] = content
}

func DeleteAgentNew(id string) {
	common.GlobalMu.Lock()
	defer common.GlobalMu.Unlock()
	delete(GlobalProject.AgentsNew, id)
}

func GetAllAgentsNew() map[string]string {
	common.GlobalMu.RLock()
	defer common.GlobalMu.RUnlock()
	return common.CloneMap(GlobalProject.AgentsNew)
}

func SafeDeleteAgentDownstream(agentPNS, downstreamID string) {
	common.GlobalMu.Lock()
	defer common.GlobalMu.Unlock()
	if a, exists := GlobalProject.PNSAgents[agentPNS]; exists {
		a.DeleteDownstream(downstreamID)
	}
}

func SafeSetAgentDownstream(agentPNS, downstreamID string, ch *chan map[string]interface{}) {
	common.GlobalMu.Lock()
	defer common.GlobalMu.Unlock()
	if a, exists := GlobalProject.PNSAgents[agentPNS]; exists {
		a.SetDownstream(downstreamID, ch)
	}
}

// GetProjectAgents returns all agents used by this project, dynamically calculated from FlowNodes
func (p *Project) GetProjectAgents() map[string]*agent.Agent {
	if p.privateTestRuntime {
		return p.runtimeAgentMap()
	}
	agents := make(map[string]*agent.Agent)
	for _, node := range p.FlowNodes {
		if node.ToType == "AGENT" && node.ToInit {
			if a, exists := GetPNSAgent(node.ToPNS); exists {
				agents[node.ToPNS] = a
			}
		}
		if node.FromType == "AGENT" && node.FromInit {
			if a, exists := GetPNSAgent(node.FromPNS); exists {
				agents[node.FromPNS] = a
			}
		}
	}
	return agents
}

func (p *Project) GetProjectAgentsUnsafe() map[string]*agent.Agent {
	agents := make(map[string]*agent.Agent)
	for _, node := range p.FlowNodes {
		if node.ToType == "AGENT" && node.ToInit {
			if a, exists := GlobalProject.PNSAgents[node.ToPNS]; exists {
				agents[node.ToPNS] = a
			}
		}
		if node.FromType == "AGENT" && node.FromInit {
			if a, exists := GlobalProject.PNSAgents[node.FromPNS]; exists {
				agents[node.FromPNS] = a
			}
		}
	}
	return agents
}

func ForEachAgent(fn func(id string, a *agent.Agent) bool) {
	type agentEntry struct {
		id string
		a  *agent.Agent
	}
	entries := make([]agentEntry, 0)

	common.GlobalMu.RLock()
	for id, a := range GlobalProject.Agents {
		entries = append(entries, agentEntry{id: id, a: a})
	}
	common.GlobalMu.RUnlock()

	for _, entry := range entries {
		if !fn(entry.id, entry.a) {
			break
		}
	}
}

func getLocalAggregatedAgentStatus(agentID string) common.Status {
	common.GlobalMu.RLock()
	defer common.GlobalMu.RUnlock()

	var hasTemplate bool
	var templateStatus common.Status
	if tmpl, exists := GlobalProject.Agents[agentID]; exists && tmpl != nil {
		hasTemplate = true
		templateStatus = tmpl.Status
	}

	var hasRunning, hasStarting, hasStopping, hasError bool
	for _, a := range GlobalProject.PNSAgents {
		if a == nil || a.Id != agentID {
			continue
		}
		switch a.Status {
		case common.StatusRunning:
			hasRunning = true
		case common.StatusStarting:
			hasStarting = true
		case common.StatusStopping:
			hasStopping = true
		case common.StatusError:
			hasError = true
		}
	}

	// Determine aggregated status with a simple priority:
	// error > running > starting > stopping > template/else (default stopped)
	if hasError || (hasTemplate && templateStatus == common.StatusError) {
		return common.StatusError
	}
	if hasRunning || (hasTemplate && templateStatus == common.StatusRunning) {
		return common.StatusRunning
	}
	if hasStarting || (hasTemplate && templateStatus == common.StatusStarting) {
		return common.StatusStarting
	}
	if hasStopping || (hasTemplate && templateStatus == common.StatusStopping) {
		return common.StatusStopping
	}
	if hasTemplate {
		return templateStatus
	}
	return common.StatusStopped
}

func collectProjectsReferencingAgent(agentID string) []string {
	common.GlobalMu.RLock()
	defer common.GlobalMu.RUnlock()

	projects := make([]string, 0)
	for projectID, proj := range GlobalProject.Projects {
		if proj == nil {
			continue
		}
		for _, node := range proj.BackUpFlowNodes {
			if (node.FromType == "AGENT" && node.FromID == agentID) || (node.ToType == "AGENT" && node.ToID == agentID) {
				projects = append(projects, projectID)
				break
			}
		}
	}
	return projects
}

// GetAggregatedAgentStatus returns the local-node view aggregated across the template
// agent and this process's PNS agent instances. It is kept for local inspection and as
// a fallback when cluster-wide Redis state is unavailable.
func GetAggregatedAgentStatus(agentID string) common.Status {
	return getLocalAggregatedAgentStatus(agentID)
}

// GetClusterAggregatedAgentStatus derives an agent's cluster-wide runtime status from
// project real-state hashes in Redis. This avoids mixing local in-memory PNS state with
// cluster-wide traffic metrics in the UI.
func GetClusterAggregatedAgentStatus(agentID string) common.Status {
	projectIDs := collectProjectsReferencingAgent(agentID)
	if len(projectIDs) == 0 {
		return getLocalAggregatedAgentStatus(agentID)
	}

	nodeSet := make(map[string]struct{})
	if nodeID := strings.TrimSpace(common.GetNodeID()); nodeID != "" {
		nodeSet[nodeID] = struct{}{}
	}
	if nodes, err := common.GetKnownNodes(); err == nil {
		for _, nodeID := range nodes {
			nodeID = strings.TrimSpace(nodeID)
			if nodeID != "" {
				nodeSet[nodeID] = struct{}{}
			}
		}
	}

	hasStateData := false
	var hasRunning, hasStarting, hasStopping, hasError bool
	for nodeID := range nodeSet {
		nodeStates, err := common.GetAllProjectRealStates(nodeID)
		if err != nil {
			continue
		}
		hasStateData = true
		for _, projectID := range projectIDs {
			switch common.Status(nodeStates[projectID]) {
			case common.StatusRunning:
				hasRunning = true
			case common.StatusStarting:
				hasStarting = true
			case common.StatusStopping:
				hasStopping = true
			case common.StatusError:
				hasError = true
			}
		}
	}

	// Prefer active runtime states over local template state so cluster dashboards
	// reflect whether the agent is actually serving traffic anywhere in the cluster.
	if hasRunning {
		return common.StatusRunning
	}
	if hasStarting {
		return common.StatusStarting
	}
	if hasError {
		return common.StatusError
	}
	if hasStopping {
		return common.StatusStopping
	}
	if hasStateData {
		return common.StatusStopped
	}
	return getLocalAggregatedAgentStatus(agentID)
}

// GetAggregatedAgentDailyStats returns aggregated daily call count and average latency (ms)
// for the given agent id, based on Redis-stored per-agent daily statistics. This is
// aggregated across all nodes and projects in the cluster.
func GetAggregatedAgentDailyStats(agentID string) (dailyCallCount uint64, dailyAvgLatencyMs float64) {
	stats, err := common.GetAgentDailyStats("", agentID)
	if err != nil {
		logger.Error("Failed to get agent daily stats from Redis", "agent", agentID, "error", err)
		return 0, 0
	}
	return stats.CallCount, stats.AvgLatencyMs
}

// SafeDeleteAgent safely deletes an agent with all necessary validations and locking
func SafeDeleteAgentComponent(id string) ([]string, error) {
	var componentToStop *agent.Agent
	var shouldStop bool

	common.GlobalMu.Lock()

	_, componentExists := GlobalProject.Agents[id]
	if !componentExists {
		_, tempExists := GlobalProject.AgentsNew[id]
		common.GlobalMu.Unlock()
		if !tempExists {
			return nil, fmt.Errorf("agent not found: %s", id)
		}
		common.GlobalMu.Lock()
		delete(GlobalProject.AgentsNew, id)
		common.GlobalMu.Unlock()
		common.DeleteRawConfigUnsafe("agent", id)
		return []string{}, nil
	}

	// Check all projects (running or not) that reference this agent in flow
	var referringProjects []string
	for projectID, proj := range GlobalProject.Projects {
		if proj == nil {
			continue
		}
		for _, node := range proj.BackUpFlowNodes {
			if (node.FromType == "AGENT" && node.FromID == id) || (node.ToType == "AGENT" && node.ToID == id) {
				referringProjects = append(referringProjects, projectID)
				break
			}
		}
	}
	if len(referringProjects) > 0 {
		common.GlobalMu.Unlock()
		return nil, fmt.Errorf("agent %s is referenced by project(s): %v", id, referringProjects)
	}

	if a, exists := GlobalProject.Agents[id]; exists {
		if CalculateRefCountUnsafe(id) == 0 {
			componentToStop = a
			shouldStop = true
			logger.Info("Scheduling agent component for deletion", "id", id)
		}
	}

	if shouldStop {
		delete(GlobalProject.Agents, id)
		delete(GlobalProject.AgentsNew, id)
	}

	common.GlobalMu.Unlock()

	if shouldStop && componentToStop != nil {
		_ = componentToStop.Stop()
		common.DeleteRawConfigUnsafe("agent", id)
	}

	return []string{}, nil
}

// Skill accessors
func GetSkill(id string) (*skill.Skill, bool) {
	common.GlobalMu.RLock()
	defer common.GlobalMu.RUnlock()
	s, exists := GlobalProject.Skills[id]
	return s, exists
}

func SetSkill(id string, s *skill.Skill) {
	common.GlobalMu.Lock()
	defer common.GlobalMu.Unlock()
	if GlobalProject.Skills == nil {
		GlobalProject.Skills = make(map[string]*skill.Skill)
	}
	GlobalProject.Skills[id] = s
}

func DeleteSkill(id string) {
	common.GlobalMu.Lock()
	defer common.GlobalMu.Unlock()
	delete(GlobalProject.Skills, id)
}

func GetAllSkills() map[string]*skill.Skill {
	common.GlobalMu.RLock()
	defer common.GlobalMu.RUnlock()
	return common.CloneMap(GlobalProject.Skills)
}

func GetSkillsCount() int {
	common.GlobalMu.RLock()
	defer common.GlobalMu.RUnlock()
	return len(GlobalProject.Skills)
}

func GetSkillNew(id string) (string, bool) {
	common.GlobalMu.RLock()
	defer common.GlobalMu.RUnlock()
	content, exists := GlobalProject.SkillsNew[id]
	return content, exists
}

func SetSkillNew(id string, content string) {
	common.GlobalMu.Lock()
	defer common.GlobalMu.Unlock()
	if GlobalProject.SkillsNew == nil {
		GlobalProject.SkillsNew = make(map[string]string)
	}
	GlobalProject.SkillsNew[id] = content
}

func DeleteSkillNew(id string) {
	common.GlobalMu.Lock()
	defer common.GlobalMu.Unlock()
	delete(GlobalProject.SkillsNew, id)
}

func GetAllSkillsNew() map[string]string {
	common.GlobalMu.RLock()
	defer common.GlobalMu.RUnlock()
	return common.CloneMap(GlobalProject.SkillsNew)
}

func ForEachSkill(fn func(id string, s *skill.Skill) bool) {
	type skillEntry struct {
		id string
		s  *skill.Skill
	}
	entries := make([]skillEntry, 0)

	common.GlobalMu.RLock()
	for id, s := range GlobalProject.Skills {
		entries = append(entries, skillEntry{id: id, s: s})
	}
	common.GlobalMu.RUnlock()

	for _, entry := range entries {
		if !fn(entry.id, entry.s) {
			break
		}
	}
}

func SafeDeleteSkillComponent(id string) ([]string, error) {
	common.GlobalMu.Lock()

	_, componentExists := GlobalProject.Skills[id]
	if !componentExists {
		_, tempExists := GlobalProject.SkillsNew[id]
		common.GlobalMu.Unlock()
		if !tempExists {
			return nil, fmt.Errorf("skill not found: %s", id)
		}
		common.GlobalMu.Lock()
		delete(GlobalProject.SkillsNew, id)
		common.GlobalMu.Unlock()
		common.DeleteRawConfigUnsafe("skill", id)
		return []string{}, nil
	}

	// Check if any agent references this skill (formal config or temp)
	var referringAgents []string
	for agentID, a := range GlobalProject.Agents {
		if a == nil || a.Config == nil {
			continue
		}
		for _, sk := range a.Config.Skills {
			if sk == id {
				referringAgents = append(referringAgents, agentID)
				break
			}
		}
	}
	for agentID, raw := range GlobalProject.AgentsNew {
		skillIDs, err := agent.ParseSkillIDsFromRaw(raw)
		if err != nil {
			continue
		}
		for _, sk := range skillIDs {
			if sk == id {
				referringAgents = append(referringAgents, agentID)
				break
			}
		}
	}
	if len(referringAgents) > 0 {
		common.GlobalMu.Unlock()
		return nil, fmt.Errorf("skill %s is referenced by agent(s): %v", id, referringAgents)
	}

	delete(GlobalProject.Skills, id)
	delete(GlobalProject.SkillsNew, id)

	common.GlobalMu.Unlock()

	common.DeleteRawConfigUnsafe("skill", id)
	return []string{}, nil
}

// New/Temporary content accessors
func GetProjectNew(id string) (string, bool) {
	common.GlobalMu.RLock()
	defer common.GlobalMu.RUnlock()
	content, exists := GlobalProject.ProjectsNew[id]
	return content, exists
}

func SetProjectNew(id string, content string) {
	common.GlobalMu.Lock()
	defer common.GlobalMu.Unlock()
	if GlobalProject.ProjectsNew == nil {
		GlobalProject.ProjectsNew = make(map[string]string)
	}
	GlobalProject.ProjectsNew[id] = content
}

func DeleteProjectNew(id string) {
	common.GlobalMu.Lock()
	defer common.GlobalMu.Unlock()
	delete(GlobalProject.ProjectsNew, id)
}

func GetInputNew(id string) (string, bool) {
	common.GlobalMu.RLock()
	defer common.GlobalMu.RUnlock()
	content, exists := GlobalProject.InputsNew[id]
	return content, exists
}

func SetInputNew(id string, content string) {
	common.GlobalMu.Lock()
	defer common.GlobalMu.Unlock()
	if GlobalProject.InputsNew == nil {
		GlobalProject.InputsNew = make(map[string]string)
	}
	GlobalProject.InputsNew[id] = content
}

func DeleteInputNew(id string) {
	common.GlobalMu.Lock()
	defer common.GlobalMu.Unlock()
	delete(GlobalProject.InputsNew, id)
}

func GetOutputNew(id string) (string, bool) {
	common.GlobalMu.RLock()
	defer common.GlobalMu.RUnlock()
	content, exists := GlobalProject.OutputsNew[id]
	return content, exists
}

func SetOutputNew(id string, content string) {
	common.GlobalMu.Lock()
	defer common.GlobalMu.Unlock()
	if GlobalProject.OutputsNew == nil {
		GlobalProject.OutputsNew = make(map[string]string)
	}
	GlobalProject.OutputsNew[id] = content
}

func DeleteOutputNew(id string) {
	common.GlobalMu.Lock()
	defer common.GlobalMu.Unlock()
	delete(GlobalProject.OutputsNew, id)
}

func GetRulesetNew(id string) (string, bool) {
	common.GlobalMu.RLock()
	defer common.GlobalMu.RUnlock()
	content, exists := GlobalProject.RulesetsNew[id]
	return content, exists
}

func SetRulesetNew(id string, content string) {
	common.GlobalMu.Lock()
	defer common.GlobalMu.Unlock()
	if GlobalProject.RulesetsNew == nil {
		GlobalProject.RulesetsNew = make(map[string]string)
	}
	GlobalProject.RulesetsNew[id] = content
}

func DeleteRulesetNew(id string) {
	common.GlobalMu.Lock()
	defer common.GlobalMu.Unlock()
	delete(GlobalProject.RulesetsNew, id)
}

// Component validation helpers
func ValidateComponent(componentType, componentID string) (exists bool, tempExists bool) {
	common.GlobalMu.RLock()
	defer common.GlobalMu.RUnlock()

	switch componentType {
	case "INPUT":
		_, exists = GlobalProject.Inputs[componentID]
		_, tempExists = GlobalProject.InputsNew[componentID]
	case "OUTPUT":
		_, exists = GlobalProject.Outputs[componentID]
		_, tempExists = GlobalProject.OutputsNew[componentID]
	case "RULESET":
		_, exists = GlobalProject.Rulesets[componentID]
		_, tempExists = GlobalProject.RulesetsNew[componentID]
	case "AGENT":
		_, exists = GlobalProject.Agents[componentID]
		_, tempExists = GlobalProject.AgentsNew[componentID]
	}
	return exists, tempExists
}

// Safe iteration functions
func ForEachProject(fn func(id string, project *Project) bool) {
	common.GlobalMu.RLock()
	defer common.GlobalMu.RUnlock()

	for id, proj := range GlobalProject.Projects {
		if !fn(id, proj) {
			break
		}
	}
}

// Unsafe iteration functions - use with caution, caller must ensure proper locking
func ForEachProjectUnsafa(fn func(id string, project *Project) bool) {
	for id, proj := range GlobalProject.Projects {
		if !fn(id, proj) {
			break
		}
	}
}

func ForEachInput(fn func(id string, inp *input.Input) bool) {
	common.GlobalMu.RLock()
	defer common.GlobalMu.RUnlock()

	for id, inp := range GlobalProject.Inputs {
		if !fn(id, inp) {
			break
		}
	}
}

func ForEachOutput(fn func(id string, out *output.Output) bool) {
	common.GlobalMu.RLock()
	defer common.GlobalMu.RUnlock()

	for id, out := range GlobalProject.Outputs {
		if !fn(id, out) {
			break
		}
	}
}

func ForEachRuleset(fn func(id string, rs *rules_engine.Ruleset) bool) {
	common.GlobalMu.RLock()
	defer common.GlobalMu.RUnlock()

	for id, rs := range GlobalProject.Rulesets {
		if !fn(id, rs) {
			break
		}
	}
}

// Helper function to safely access input downstream
func SafeDeleteInputDownstream(inputID, downstreamID string) {
	common.GlobalMu.Lock()
	defer common.GlobalMu.Unlock()

	if i, exists := GlobalProject.Inputs[inputID]; exists {
		i.DeleteDownstream(downstreamID)
	}
}

func SafeSetInputDownstream(inputID, downstreamID string, ch *chan map[string]interface{}) {
	common.GlobalMu.Lock()
	defer common.GlobalMu.Unlock()

	if i, exists := GlobalProject.Inputs[inputID]; exists {
		i.SetDownstream(downstreamID, ch)
	}
}

// Helper function to safely access input downstream
func SafeDeleteRulesetDownstream(rulesetID, downstreamID string) {
	common.GlobalMu.Lock()
	defer common.GlobalMu.Unlock()

	if i, exists := GlobalProject.Rulesets[rulesetID]; exists {
		i.DeleteDownstream(downstreamID)
	}
}

func SafeDeletePNSRulesetDownstream(rulesetPNS, downstreamID string) {
	common.GlobalMu.Lock()
	defer common.GlobalMu.Unlock()

	if i, exists := GlobalProject.PNSRulesets[rulesetPNS]; exists {
		i.DeleteDownstream(downstreamID)
	}
}

func SafeSetPNSRulesetDownstream(rulesetPNS, downstreamID string, ch *chan map[string]interface{}) {
	common.GlobalMu.Lock()
	defer common.GlobalMu.Unlock()

	if i, exists := GlobalProject.PNSRulesets[rulesetPNS]; exists {
		i.SetDownstream(downstreamID, ch)
	}
}

// GetAllProjectsNew returns a copy of all projects new map
func GetAllProjectsNew() map[string]string {
	common.GlobalMu.RLock()
	defer common.GlobalMu.RUnlock()

	return common.CloneMap(GlobalProject.ProjectsNew)
}

// GetAllInputsNew returns a copy of all inputs new map
func GetAllInputsNew() map[string]string {
	common.GlobalMu.RLock()
	defer common.GlobalMu.RUnlock()

	return common.CloneMap(GlobalProject.InputsNew)
}

// GetAllOutputsNew returns a copy of all outputs new map
func GetAllOutputsNew() map[string]string {
	common.GlobalMu.RLock()
	defer common.GlobalMu.RUnlock()

	return common.CloneMap(GlobalProject.OutputsNew)
}

// GetAllRulesetsNew returns a copy of all rulesets new map
func GetAllRulesetsNew() map[string]string {
	common.GlobalMu.RLock()
	defer common.GlobalMu.RUnlock()

	return common.CloneMap(GlobalProject.RulesetsNew)
}

// GetInputsCount returns the count of inputs
func GetInputsCount() int {
	common.GlobalMu.RLock()
	defer common.GlobalMu.RUnlock()
	return len(GlobalProject.Inputs)
}

// GetOutputsCount returns the count of outputs
func GetOutputsCount() int {
	common.GlobalMu.RLock()
	defer common.GlobalMu.RUnlock()
	return len(GlobalProject.Outputs)
}

// GetRulesetsCount returns the count of rulesets
func GetRulesetsCount() int {
	common.GlobalMu.RLock()
	defer common.GlobalMu.RUnlock()
	return len(GlobalProject.Rulesets)
}

// ===== Safe deletion functions with internal locking =====

// SafeDeleteRuleset safely deletes a ruleset with all necessary validations and locking
func SafeDeleteRuleset(id string) ([]string, error) {
	// Phase 1: Perform all checks and prepare for deletion
	var componentToStop *rules_engine.Ruleset
	var shouldStop bool

	common.GlobalMu.Lock()

	// Check if component exists
	_, componentExists := GlobalProject.Rulesets[id]
	if !componentExists {
		// Check if only exists in temporary storage
		_, tempExists := GlobalProject.RulesetsNew[id]
		common.GlobalMu.Unlock()
		if !tempExists {
			return nil, fmt.Errorf("ruleset not found: %s", id)
		}
		// Only exists in temp, just remove from temp
		common.GlobalMu.Lock()
		delete(GlobalProject.RulesetsNew, id)
		common.GlobalMu.Unlock()
		common.DeleteRawConfigUnsafe("ruleset", id)
		return []string{}, nil
	}

	// Block deletion while any saved project still references this component.
	// CheckExist uses BackUpFlowNodes, so stopped projects remain protected.
	for projectID, proj := range GlobalProject.Projects {
		if proj.CheckExist("RULESET", id) {
			common.GlobalMu.Unlock()
			return nil, fmt.Errorf("ruleset %s is referenced by project %s", id, projectID)
		}
	}

	// Check if component should be stopped using unsafe version
	if rs, exists := GlobalProject.Rulesets[id]; exists {
		if CalculateRefCountUnsafe(id) == 0 {
			componentToStop = rs
			shouldStop = true
			logger.Info("Scheduling ruleset component for deletion", "id", id)
		}
	}

	// Remove from global mappings if stopping
	if shouldStop {
		delete(GlobalProject.Rulesets, id)
		delete(GlobalProject.RulesetsNew, id)
	}

	common.GlobalMu.Unlock()

	// Phase 2: Execute stop operation outside of lock
	if shouldStop && componentToStop != nil {
		_ = componentToStop.Stop()
		common.GlobalDailyStatsManager.CollectAllComponentsData()
		common.DeleteRawConfigUnsafe("ruleset", id)
	}

	return []string{}, nil
}

// SafeDeleteInput safely deletes an input with all necessary validations and locking
func SafeDeleteInput(id string) ([]string, error) {
	// Phase 1: Perform all checks and prepare for deletion
	var componentToStop *input.Input
	var shouldStop bool

	common.GlobalMu.Lock()

	// Check if component exists
	_, componentExists := GlobalProject.Inputs[id]
	if !componentExists {
		// Check if only exists in temporary storage
		_, tempExists := GlobalProject.InputsNew[id]
		common.GlobalMu.Unlock()
		if !tempExists {
			return nil, fmt.Errorf("input not found: %s", id)
		}
		// Only exists in temp, just remove from temp
		common.GlobalMu.Lock()
		delete(GlobalProject.InputsNew, id)
		common.GlobalMu.Unlock()
		common.DeleteRawConfigUnsafe("input", id)
		return []string{}, nil
	}

	// Block deletion while any saved project still references this component.
	for projectID, proj := range GlobalProject.Projects {
		if proj.CheckExist("INPUT", id) {
			common.GlobalMu.Unlock()
			return nil, fmt.Errorf("input %s is referenced by project %s", id, projectID)
		}
	}

	// Check if component should be stopped using unsafe version
	if inp, exists := GlobalProject.Inputs[id]; exists {
		if CalculateRefCountUnsafe(id) == 0 {
			componentToStop = inp
			shouldStop = true
			logger.Info("Scheduling input component for deletion", "id", id)
		}
	}

	// Remove from global mappings if stopping
	if shouldStop {
		delete(GlobalProject.Inputs, id)
		delete(GlobalProject.InputsNew, id)
	}

	common.GlobalMu.Unlock()

	// Phase 2: Execute stop operation outside of lock
	if shouldStop && componentToStop != nil {
		_ = componentToStop.Stop()
		common.GlobalDailyStatsManager.CollectAllComponentsData()
		common.DeleteRawConfigUnsafe("input", id)
	}

	return []string{}, nil
}

// SafeDeleteOutput safely deletes an output with all necessary validations and locking
func SafeDeleteOutput(id string) ([]string, error) {
	// Phase 1: Perform all checks and prepare for deletion
	var componentToStop *output.Output
	var shouldStop bool

	common.GlobalMu.Lock()

	// Check if component exists
	_, componentExists := GlobalProject.Outputs[id]
	if !componentExists {
		// Check if only exists in temporary storage
		_, tempExists := GlobalProject.OutputsNew[id]
		common.GlobalMu.Unlock()
		if !tempExists {
			return nil, fmt.Errorf("output not found: %s", id)
		}
		// Only exists in temp, just remove from temp
		common.GlobalMu.Lock()
		delete(GlobalProject.OutputsNew, id)
		common.GlobalMu.Unlock()
		common.DeleteRawConfigUnsafe("output", id)
		return []string{}, nil
	}

	// Block deletion while any saved project still references this component.
	for projectID, proj := range GlobalProject.Projects {
		if proj.CheckExist("OUTPUT", id) {
			common.GlobalMu.Unlock()
			return nil, fmt.Errorf("output %s is referenced by project %s", id, projectID)
		}
	}

	// Check if component should be stopped using unsafe version
	if out, exists := GlobalProject.Outputs[id]; exists {
		if CalculateRefCountUnsafe(id) == 0 {
			componentToStop = out
			shouldStop = true
			logger.Info("Scheduling output component for deletion", "id", id)
		}
	}

	// Remove from global mappings if stopping
	if shouldStop {
		delete(GlobalProject.Outputs, id)
		delete(GlobalProject.OutputsNew, id)
	}

	common.GlobalMu.Unlock()

	// Phase 2: Execute stop operation outside of lock
	if shouldStop && componentToStop != nil {
		_ = componentToStop.Stop()
		common.GlobalDailyStatsManager.CollectAllComponentsData()
		common.DeleteRawConfigUnsafe("output", id)
	}

	return []string{}, nil
}

// SafeDeleteProject safely deletes a project with all necessary validations and locking
func SafeDeleteProject(id string) ([]string, error) {
	common.GlobalMu.Lock()
	defer common.GlobalMu.Unlock()

	// Check if component exists
	proj, componentExists := GlobalProject.Projects[id]
	if !componentExists {
		// Check if only exists in temporary storage
		_, tempExists := GlobalProject.ProjectsNew[id]
		if !tempExists {
			return nil, fmt.Errorf("project not found: %s", id)
		}
		// Only exists in temp, just remove from temp
		delete(GlobalProject.ProjectsNew, id)
		common.DeleteRawConfigUnsafe("project", id)
		return []string{}, nil
	}

	// Stop project if running
	if proj.GetStatus() == common.StatusRunning || proj.GetStatus() == common.StatusStarting || proj.GetStatus() == common.StatusError {
		logger.Info("Stopping running project before deletion", "project_id", id)

		// Temporarily release lock for stop operation to prevent deadlock
		common.GlobalMu.Unlock()

		// Note: Project.Stop() already includes final statistics collection
		if err := proj.Stop(true); err != nil {
			logger.Error("Failed to stop project before deletion", "error", err)
		}

		// Re-acquire lock after stop
		common.GlobalMu.Lock()

		// Wait for project to fully stop
		timeout := time.After(30 * time.Second)
		ticker := time.NewTicker(500 * time.Millisecond)
		defer ticker.Stop()

		for {
			select {
			case <-timeout:
				return nil, fmt.Errorf("timeout waiting for project to stop")
			case <-ticker.C:
				// Check project status without additional locking since we already hold the lock
				if proj.GetStatus() == common.StatusStopped {
					goto projectStopped
				}
			}
		}
	projectStopped:
		logger.Info("Project stopped successfully before deletion", "project_id", id)
	}

	// Remove from global mappings
	delete(GlobalProject.Projects, id)
	delete(GlobalProject.ProjectsNew, id)
	common.DeleteRawConfigUnsafe("project", id)

	return []string{id}, nil
}
