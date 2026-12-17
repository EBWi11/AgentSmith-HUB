package project

import (
	"AgentSmith-HUB/agent"
	"AgentSmith-HUB/common"
	"AgentSmith-HUB/input"
	"AgentSmith-HUB/output"
	"AgentSmith-HUB/rules_engine"
	"context"
	"errors"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
)

func TestSharedRulesetReloadKeepsQueueAndRoutes(t *testing.T) {
	const id = "reload_rules"
	const pns = "INPUT.reload_input.RULESET." + id
	const oldConfig = `<root type="DETECTION" name="Reload"><rule id="old" name="Old"><check type="EQU" field="event">match</check></rule></root>`
	const newConfig = `<root type="DETECTION" name="Reload"><rule id="new" name="New"><check type="EQU" field="event">match</check></rule></root>`

	old, err := rules_engine.NewRuleset("", oldConfig, id)
	if err != nil {
		t.Fatal(err)
	}
	old.ProjectNodeSequence = pns
	template, err := rules_engine.NewRuleset("", newConfig, id)
	if err != nil {
		t.Fatal(err)
	}
	SetRuleset(id, template)
	SetPNSRuleset(pns, old)
	in := &input.Input{Id: "reload_input"}
	incoming := make(chan map[string]interface{}, 2)
	routeA := make(chan map[string]interface{}, 2)
	routeB := make(chan map[string]interface{}, 2)
	in.SetDownstream(pns, &incoming)
	old.UpStream[pns] = &incoming
	old.SetDownstream("route-a", &routeA)
	old.SetDownstream("route-b", &routeB)
	if err := old.Start(); err != nil {
		t.Fatal(err)
	}

	flow := FlowNode{ToType: "RULESET", ToID: id, ToPNS: pns, ToInit: true}
	a := &Project{Id: "reload-a", Status: common.StatusRunning, FlowNodes: []FlowNode{flow}, Rulesets: map[string]*rules_engine.Ruleset{pns: old}}
	b := &Project{Id: "reload-b", Status: common.StatusRunning, FlowNodes: []FlowNode{flow}, Rulesets: map[string]*rules_engine.Ruleset{pns: old}}
	SetProject(a.Id, a)
	SetProject(b.Id, b)
	t.Cleanup(func() {
		live, _ := GetPNSRuleset(pns)
		_ = live.StopForTesting(time.Second)
		DeletePNSRuleset(pns)
		DeleteRuleset(id)
		DeleteProject(a.Id)
		DeleteProject(b.Id)
	})

	in.ProcessTestData(map[string]interface{}{"event": "match"})
	assertRuleHit(t, routeA, id+".old")
	assertRuleHit(t, routeB, id+".old")

	for _, p := range []*Project{a, b} {
		if err := p.HotReloadRuleset(id, "test"); err != nil {
			t.Fatal(err)
		}
		if live := p.GetProjectRulesets()[pns]; live == old || live.UpStream[pns] != &incoming {
			t.Fatal("project did not adopt the replacement with the original input queue")
		}
	}

	in.ProcessTestData(map[string]interface{}{"event": "match"})
	assertRuleHit(t, routeA, id+".new")
	assertRuleHit(t, routeB, id+".new")
}

func assertRuleHit(t *testing.T, route <-chan map[string]interface{}, want string) {
	t.Helper()
	select {
	case msg := <-route:
		if msg[rules_engine.HitRuleIdFieldName] != want {
			t.Fatalf("rule hit = %#v, want %s", msg[rules_engine.HitRuleIdFieldName], want)
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("timed out waiting for %s", want)
	}
}

func TestConvergingInputsDoNotFeedAnotherProject(t *testing.T) {
	rulesetID := "merged_rules"
	ruleset, err := rules_engine.NewRuleset("", `<root type="DETECTION" name="Merge"><rule id="hit" name="Hit"><check type="EQU" field="event">match</check></rule></root>`, rulesetID)
	if err != nil {
		t.Fatal(err)
	}
	SetRuleset(rulesetID, ruleset)
	t.Cleanup(func() { DeleteRuleset(rulesetID) })

	for _, id := range []string{"merge_input_a", "merge_input_b"} {
		SetInput(id, &input.Input{Id: id})
		t.Cleanup(func() { DeleteInput(id) })
	}

	initProject := func(id string, inputIDs ...string) *Project {
		p := &Project{
			Id: id, Status: common.StatusRunning,
			Inputs: make(map[string]*input.Input), Rulesets: make(map[string]*rules_engine.Ruleset),
			Outputs: make(map[string]*output.Output), Agents: make(map[string]*agent.Agent),
			MsgChannels: make(map[string]*chan map[string]interface{}),
		}
		for _, inputID := range inputIDs {
			p.FlowNodes = append(p.FlowNodes, FlowNode{FromType: "INPUT", FromID: inputID, ToType: "RULESET", ToID: rulesetID})
		}
		p.getPNS()
		if err := p.initComponents(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			for pns, rs := range p.GetProjectRulesets() {
				_ = rs.StopAfterReload()
				DeletePNSRuleset(pns)
			}
		})
		return p
	}
	a := initProject("merge-a", "merge_input_a")
	b := initProject("merge-b", "merge_input_a", "merge_input_b")

	aPNS, bPNS := a.FlowNodes[0].ToPNS, b.FlowNodes[0].ToPNS
	if aPNS == bPNS || b.FlowNodes[1].ToPNS != bPNS {
		t.Fatalf("incorrect merge identities %q and %q", aPNS, bPNS)
	}
	inB, _ := GetInput("merge_input_b")
	inB.ProcessTestData(map[string]interface{}{"event": "match"})
	if len(*a.MsgChannels[aPNS]) != 0 || len(*b.MsgChannels[bPNS]) != 1 {
		t.Fatal("event from B-only input was routed outside project B")
	}

	reordered := append([]FlowNode(nil), b.FlowNodes...)
	reordered[0], reordered[1] = reordered[1], reordered[0]
	AssignFlowNodePNS(reordered, "")
	if reordered[0].ToPNS != bPNS || reordered[1].ToPNS != bPNS {
		t.Fatal("reordering the merge changed the runtime identity")
	}
}

type stagedRuntime struct {
	work    common.PipelineWork
	stopped chan struct{}
	started chan struct{}
}

func (r *stagedRuntime) PauseProcessing(ctx context.Context) (func(), error) {
	return r.work.Pause(ctx)
}

func (r *stagedRuntime) Start() error {
	close(r.started)
	return nil
}

func (r *stagedRuntime) StopAfterReload() error {
	close(r.stopped)
	return nil
}

func TestBusyReloadResumesCurrentRuntime(t *testing.T) {
	old := &stagedRuntime{stopped: make(chan struct{})}
	replacement := &stagedRuntime{started: make(chan struct{}), stopped: make(chan struct{})}
	interrupted, _ := old.work.Enter(nil)
	defer old.work.Leave()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	result := make(chan error, 1)
	published := false
	go func() {
		result <- replaceRuntime(ctx, old, replacement, func() { published = true })
	}()

	select {
	case <-interrupted:
	case <-time.After(time.Second):
		t.Fatal("reload did not start waiting for the current runtime")
	}
	cancel()
	select {
	case err := <-result:
		if !errors.Is(err, ErrReloadBusy) || published {
			t.Fatalf("busy reload returned %v, published=%v", err, published)
		}
	case <-time.After(time.Second):
		t.Fatal("reload did not return after cancellation")
	}
	select {
	case <-old.stopped:
		t.Fatal("the current runtime was stopped")
	default:
	}
	select {
	case <-replacement.stopped:
	default:
		t.Fatal("the staged replacement was left running")
	}

	stop := make(chan struct{})
	resumed := make(chan bool, 1)
	go func() {
		_, entered := old.work.Enter(stop)
		if entered {
			old.work.Leave()
		}
		resumed <- entered
	}()
	select {
	case entered := <-resumed:
		if !entered {
			t.Fatal("the current runtime did not resume")
		}
	case <-time.After(time.Second):
		close(stop)
		t.Fatal("the current runtime stayed paused")
	}
}

func TestReloadKeepsEventsQueuedUntilReplacementCanRead(t *testing.T) {
	old := &stagedRuntime{stopped: make(chan struct{})}
	replacement := &stagedRuntime{started: make(chan struct{}), stopped: make(chan struct{})}
	interrupt, _ := old.work.Enter(nil)
	oldActive := true
	defer func() {
		if oldActive {
			old.work.Leave()
		}
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	queue := make(chan string, 1)
	delivered := make(chan string, 1)
	go func() {
		<-replacement.started
		_, entered := replacement.work.Enter(ctx.Done())
		if entered {
			defer replacement.work.Leave()
			delivered <- <-queue
		}
	}()

	result := make(chan error, 1)
	published := false
	go func() {
		result <- replaceRuntime(ctx, old, replacement, func() { published = true })
	}()

	select {
	case <-interrupt:
	case <-ctx.Done():
		t.Fatal("reload did not pause the old runtime")
	}
	queue <- "during replacement"
	if len(queue) != 1 {
		t.Fatal("replacement started taking events while the old runtime was still active")
	}
	old.work.Leave()
	oldActive = false

	select {
	case err := <-result:
		if err != nil || !published {
			t.Fatalf("replacement not published, error=%v", err)
		}
	case <-ctx.Done():
		t.Fatal("reload did not complete")
	}
	select {
	case got := <-delivered:
		if got != "during replacement" {
			t.Fatalf("unexpected queued event: %q", got)
		}
	case <-ctx.Done():
		t.Fatal("event queued during replacement was not delivered")
	}
}

func TestSharedAgentReloadAdoptsNewConfigWithoutRestart(t *testing.T) {
	const id = "agent_reload"
	const pns = "INPUT.agent_source.AGENT." + id
	old, err := agent.NewAgent("", "system_prompt: old prompt\nconcurrency: 2", id)
	if err != nil {
		t.Fatal(err)
	}
	template, err := agent.NewAgent("", "system_prompt: new prompt\nconcurrency: 3", id)
	if err != nil {
		t.Fatal(err)
	}
	incoming := make(chan map[string]interface{}, 1)
	outgoing := make(chan map[string]interface{}, 1)
	old.UpStream[pns] = &incoming
	old.SetDownstream("next", &outgoing)
	if err := old.Start(); err != nil {
		t.Fatal(err)
	}
	SetAgent(id, template)
	SetPNSAgent(pns, old)

	flow := FlowNode{ToType: "AGENT", ToID: id, ToPNS: pns, ToInit: true}
	a := &Project{Id: "agent-project-a", Status: common.StatusRunning, FlowNodes: []FlowNode{flow}, Agents: map[string]*agent.Agent{pns: old}}
	b := &Project{Id: "agent-project-b", Status: common.StatusRunning, FlowNodes: []FlowNode{flow}, Agents: map[string]*agent.Agent{pns: old}}
	SetProject(a.Id, a)
	SetProject(b.Id, b)
	t.Cleanup(func() {
		live, _ := GetPNSAgent(pns)
		_ = live.StopWithTimeout(time.Second)
		DeleteAgent(id)
		DeletePNSAgent(pns)
		DeleteProject(a.Id)
		DeleteProject(b.Id)
	})

	if err := a.HotReloadAgent(id, "test"); err != nil {
		t.Fatal(err)
	}
	replacement := b.GetProjectAgents()[pns]
	if replacement == old || replacement.Config.SystemPrompt != "new prompt" || replacement.Config.Concurrency != 3 ||
		replacement.UpStream[pns] != &incoming || replacement.CopyDownstream()["next"] != &outgoing {
		t.Fatal("shared agent did not adopt the new config and original routes")
	}
	if err := b.HotReloadAgent(id, "test"); err != nil {
		t.Fatal(err)
	}
	if a.GetProjectAgents()[pns] != replacement {
		t.Fatal("identical shared update replaced the active agent twice")
	}
}

func TestProjectReportsTimeoutWhileAgentStillHasOutput(t *testing.T) {
	const pns = "INPUT.drain_test.AGENT.drain_test"
	incoming := make(chan map[string]interface{}, 1)
	outgoing := make(chan map[string]interface{})
	a := &agent.Agent{
		Id: "drain_test", Status: common.StatusStopped,
		Config:   &agent.AgentConfig{Timeout: "1s"},
		UpStream: map[string]*chan map[string]interface{}{pns: &incoming},
	}
	a.SetDownstream("out", &outgoing)
	if err := a.Start(); err != nil {
		t.Fatal(err)
	}
	SetPNSAgent(pns, a)
	t.Cleanup(func() {
		_ = a.StopWithTimeout(time.Second)
		DeletePNSAgent(pns)
	})
	p := &Project{Id: "agent-drain-project", FlowNodes: []FlowNode{{ToType: "AGENT", ToPNS: pns, ToInit: true}}}
	incoming <- map[string]interface{}{"id": "pending"}
	deadline := time.Now().Add(2 * time.Second)
	for a.GetProcessTotal() == 0 {
		if time.Now().After(deadline) {
			t.Fatal("agent did not accept the test event")
		}
		time.Sleep(time.Millisecond)
	}
	var work pendingWork
	work.add(p, true)
	if got := work.snapshot().Agents[pns]; got != 1 {
		t.Fatalf("expected one agent blocked on delivery, got %d", got)
	}
	if err := p.waitForCompleteDataProcessingWithTimeout(150 * time.Millisecond); err == nil {
		t.Fatal("project reported a clean drain while the agent was blocked on output")
	}
	select {
	case <-outgoing:
	case <-time.After(time.Second):
		t.Fatal("drain timeout interrupted the agent's output")
	}
	if err := p.waitForCompleteDataProcessingWithTimeout(2 * time.Second); err != nil {
		t.Fatal(err)
	}
}

func TestRulesetRepairRespectsProjectIntent(t *testing.T) {
	db := miniredis.RunT(t)
	if err := common.RedisInit(db.Addr(), ""); err != nil {
		t.Fatal(err)
	}
	defer common.GetRedisClient().Close()

	const graph = "content: |\n  INPUT.audit -> RULESET.audit\n  RULESET.audit -> OUTPUT.audit\n"
	configs := map[string]string{
		"input":   "type: kafka\nkafka:\n  brokers: [127.0.0.1:1]\n  topic: audit\n  group: audit",
		"output":  "type: print",
		"ruleset": `<root type="DETECTION"><rule id="review"><checklist condition="a"><check id="a" type="EQU" field="status">ready</check></checklist></rule></root>`,
	}
	p, err := NewProjectForTesting(graph, "audit-recovery", func(kind, id string) (string, error) {
		return configs[kind], nil
	})
	if err != nil {
		t.Fatal(err)
	}
	SetProject(p.Id, p)
	defer DeleteProject(p.Id)
	p.SetProjectStatus(common.StatusError, rules_engine.ErrUnknownConditionReference)
	if err := common.SetProjectUserIntention(p.Id, false); err != nil {
		t.Fatal(err)
	}
	if err := p.HotReloadRuleset("audit", "test"); err != nil || p.GetStatus() != common.StatusError {
		t.Fatalf("started despite stop intent: %s %v", p.GetStatus(), err)
	}
	if err := common.SetProjectUserIntention(p.Id, true); err != nil {
		t.Fatal(err)
	}
	if err := p.HotReloadRuleset("other", "test"); err != nil || p.GetStatus() != common.StatusError {
		t.Fatalf("unrelated change restarted project: %s %v", p.GetStatus(), err)
	}
	if err := p.HotReloadRuleset("audit", "test"); err != nil {
		t.Fatal(err)
	}
	defer p.StopForTesting(time.Second)
	if p.GetStatus() != common.StatusRunning || p.GetError() != nil {
		t.Fatalf("failed to recover: %s %v", p.GetStatus(), p.GetError())
	}
}
