package project

import (
	"AgentSmith-HUB/agent"
	"AgentSmith-HUB/common"
	"AgentSmith-HUB/input"
	"AgentSmith-HUB/output"
	"AgentSmith-HUB/rules_engine"
	"context"
	"fmt"
	"strings"
)

// RegisteredComponentConfig supplies the in-memory config when no file is available.
func RegisteredComponentConfig(kind, id string) (string, bool) {
	switch kind {
	case "input":
		if in, ok := GetInput(id); ok && in.Config != nil {
			return in.Config.RawConfig, true
		}
	case "output":
		if out, ok := GetOutput(id); ok && out.Config != nil {
			return out.Config.RawConfig, true
		}
	case "ruleset":
		if rs, ok := GetRuleset(id); ok {
			return rs.RawConfig, true
		}
	case "agent":
		if a, ok := GetAgent(id); ok {
			return a.RawConfig, true
		}
	case "project":
		if p, ok := GetProject(id); ok && p.Config != nil {
			return p.Config.RawConfig, true
		}
	}
	return "", false
}

// initTestingComponents binds private components and edges without using the
// production PNS registries or changing the status of component templates.
func (p *Project) initTestingComponents() error {
	p.testPipeline = common.NewTestPipeline()
	load := p.loadTestComponent
	if load == nil {
		load = func(kind, id string) (string, error) {
			if raw, ok := RegisteredComponentConfig(kind, id); ok {
				return raw, nil
			}
			return "", fmt.Errorf("%s %q not found", kind, id)
		}
	}

	for _, node := range p.FlowNodes {
		if err := p.initTestComponent(load, node.FromType, node.FromID, node.FromPNS); err != nil {
			return err
		}
		if err := p.initTestComponent(load, node.ToType, node.ToID, node.ToPNS); err != nil {
			return err
		}
	}

	for i := range p.FlowNodes {
		node := &p.FlowNodes[i]
		ch, _ := p.runtimeChannel(node.ToPNS)
		switch node.FromType {
		case "INPUT":
			in, _ := p.runtimeInput(node.FromPNS)
			in.SetDownstream(node.ToPNS, ch)
		case "RULESET":
			rs, _ := p.runtimeRuleset(node.FromPNS)
			rs.SetDownstream(node.ToPNS, ch)
		case "AGENT":
			a, _ := p.runtimeAgent(node.FromPNS)
			a.SetDownstream(node.ToPNS, ch)
		}
		node.FromInit = true
		node.ToInit = true
	}
	return nil
}

func (p *Project) initTestComponent(load func(kind, id string) (string, error), kind, id, pns string) error {
	ch, _ := p.runtimeChannel(pns)
	in, _ := p.runtimeInput(pns)
	if ch != nil || in != nil {
		return nil
	}
	raw, err := load(strings.ToLower(kind), id)
	if err != nil {
		return err
	}
	var messages chan map[string]interface{}
	switch kind {
	case "INPUT":
		in, err := input.NewInputForTesting(raw, id, pns, p.testPipeline)
		if err != nil {
			return err
		}
		p.storeRuntimeInput(pns, in)
		return nil
	case "RULESET":
		rs, err := rules_engine.NewRulesetForTesting(raw, id, pns)
		if err != nil {
			return err
		}
		messages = make(chan map[string]interface{}, common.PipelineRulesetBuffer)
		rs.UpStream[pns] = &messages
		rs.SetTestPipeline(p.testPipeline)
		p.storeRuntimeRuleset(pns, rs)
	case "AGENT":
		a, err := agent.NewAgent("", raw, id)
		if err != nil {
			return err
		}
		messages = make(chan map[string]interface{}, common.PipelineAgentBuffer)
		a.UpStream[pns] = &messages
		a.SetTestPipeline(p.testPipeline)
		a.ProjectID = p.Id
		a.ProjectNodeSequence = pns
		p.storeRuntimeAgent(pns, a)
	case "OUTPUT":
		out, err := output.NewOutputForTesting(raw, id, pns, p.testPipeline)
		if err != nil {
			return err
		}
		messages = make(chan map[string]interface{}, common.PipelineOutputBuffer)
		out.UpStream[pns] = &messages
		p.storeRuntimeOutput(pns, out)
	}
	p.storeRuntimeChannel(pns, &messages)
	return nil
}

// WaitForTestEvents waits for all injected events to traverse the project.
func (p *Project) WaitForTestEvents(ctx context.Context) bool {
	return p.testPipeline.Wait(ctx)
}

// HasPendingTestWork includes CEP expirations that can produce more output.
func (p *Project) HasPendingTestWork() bool {
	for _, rs := range p.runtimeRulesetMap() {
		if rs.HasPendingTestAbsence() || rs.GetRunningTaskCount() > 0 {
			return true
		}
	}
	return p.testPipeline.Pending()
}
