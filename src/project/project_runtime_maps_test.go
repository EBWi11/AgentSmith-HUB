package project

import (
	"sync"
	"testing"
	"time"

	"AgentSmith-HUB/agent"
	"AgentSmith-HUB/common"
	"AgentSmith-HUB/input"
	"AgentSmith-HUB/output"
	"AgentSmith-HUB/rules_engine"
)

// The HTTP layer reads the runtime component maps while a project starts or
// stops. Implementing that read as a raw map iteration races with
// initComponents/cleanup and can trip Go's "concurrent map read and map write"
// fatal error, which no recover can catch.
func TestRuntimeComponentMapAccessIsRaceFree(t *testing.T) {
	p := &Project{Id: "race_probe"}
	const rounds = 2000

	channel := make(chan map[string]interface{}, 1)

	var wg sync.WaitGroup
	wg.Add(2)

	go func() {
		defer wg.Done()
		for i := 0; i < rounds; i++ {
			p.storeRuntimeInput("PROJECT.p.INPUT.i", &input.Input{Id: "i"})
			p.storeRuntimeOutput("PROJECT.p.OUTPUT.o", &output.Output{Id: "o"})
			p.storeRuntimeRuleset("PROJECT.p.RULESET.r", &rules_engine.Ruleset{RulesetID: "r"})
			p.storeRuntimeAgent("PROJECT.p.AGENT.a", &agent.Agent{Id: "a"})
			p.storeRuntimeChannel("PROJECT.p.OUTPUT.o", &channel)
			if i%100 == 0 {
				p.resetRuntimeMaps()
			}
		}
	}()

	go func() {
		defer wg.Done()
		for i := 0; i < rounds; i++ {
			inputs, outputs, rulesets := p.RuntimeComponentIDs()
			_ = len(inputs) + len(outputs) + len(rulesets)
			_ = p.runtimeInputMap()
			_ = p.runtimeOutputMap()
			_ = p.runtimeRulesetMap()
			_, _ = p.runtimeInput("PROJECT.p.INPUT.i")
			_, _ = p.runtimeOutput("PROJECT.p.OUTPUT.o")
		}
	}()

	wg.Wait()
}

// A freshly constructed project has nil runtime maps. Reading them must not
// panic before the first start.
func TestRuntimeComponentSnapshotOnEmptyProject(t *testing.T) {
	p := &Project{Id: "empty_probe"}

	inputs, outputs, rulesets := p.RuntimeComponentIDs()
	if len(inputs) != 0 || len(outputs) != 0 || len(rulesets) != 0 {
		t.Fatalf("unexpected components on an empty project: %v %v %v", inputs, outputs, rulesets)
	}

	p.storeRuntimeRuleset("PROJECT.p.RULESET.r", &rules_engine.Ruleset{RulesetID: "r"})
	_, _, rulesets = p.RuntimeComponentIDs()
	if len(rulesets) != 1 || rulesets[0] != "PROJECT.p.RULESET.r" {
		t.Fatalf("stored ruleset missing from snapshot: %v", rulesets)
	}
}

func TestComponentMonitorDoesNotDeadlockWithConfigWriter(t *testing.T) {
	const id = "review-monitor-deadlock"
	const pns = "INPUT.review.RULESET." + id
	flow := FlowNode{ToType: "RULESET", ToID: id, ToPNS: pns, ToInit: true}
	p := &Project{Id: id, Status: common.StatusRunning, FlowNodes: make([]FlowNode, 512)}
	for i := range p.FlowNodes {
		p.FlowNodes[i] = flow
	}
	SetProject(id, p)
	t.Cleanup(func() { DeleteProject(id) })
	SetPNSRuleset(pns, &rules_engine.Ruleset{RulesetID: id})
	t.Cleanup(func() { DeletePNSRuleset(pns) })
	stop, writerDone := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(writerDone)
		for {
			select {
			case <-stop:
				return
			default:
				SetProjectNew(id, "fixture")
				DeleteProjectNew(id)
			}
		}
	}()
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; i < 100; i++ {
			checkAllProjectComponentsImpl()
		}
	}()
	select {
	case <-done:
		close(stop)
		<-writerDone
	case <-time.After(2 * time.Second):
		t.Fatal("component monitor and a config writer both blocked")
	}
}
