package project

import (
	"context"
	"errors"
	"testing"
	"time"

	"AgentSmith-HUB/common"
	"AgentSmith-HUB/rules_engine"
)

func TestShutdownIncludesSharedQueues(t *testing.T) {
	const pns = "INPUT.shutdown.RULESET.shared"
	ch := make(chan map[string]interface{}, 1)
	ch <- map[string]interface{}{"event": 1}
	p := &Project{Id: "shutdown-first", MsgChannels: map[string]*chan map[string]interface{}{pns: &ch}}
	peer := &Project{Id: "shutdown-peer", Status: common.StatusRunning, FlowNodes: []FlowNode{{ToPNS: pns}}}
	SetProject(peer.Id, peer)
	t.Cleanup(func() { DeleteProject(peer.Id) })
	var single, all pendingWork
	single.add(p, false)
	all.add(p, true)
	peer.MsgChannels = map[string]*chan map[string]interface{}{pns: &ch}
	all.add(peer, true)
	if got := all.snapshot().Queues[pns]; got != 1 {
		t.Fatalf("shared queue counted %d times", got)
	}
	if single.snapshot().busy() || !all.snapshot().busy() {
		t.Fatal("only process shutdown should drain shared queues")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()
	if !errors.Is(all.wait(ctx), context.DeadlineExceeded) {
		t.Fatal("reported success with a pending message")
	}
	<-ch
	if all.snapshot().busy() {
		t.Fatal("empty queue marked busy")
	}
}

func TestShutdownBlocksNewProjectStarts(t *testing.T) {
	previous := GlobalProject.Projects
	GlobalProject.Projects = make(map[string]*Project)
	t.Cleanup(func() {
		GlobalProject.Projects = previous
		shuttingDown.Store(false)
	})
	ch := make(chan map[string]interface{}, 1)
	ch <- map[string]interface{}{"id": 1}
	p := &Project{Id: "shutdown-test", Status: common.StatusRunning, Testing: true, MsgChannels: map[string]*chan map[string]interface{}{"pending": &ch}}
	SetProject(p.Id, p)
	short, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()
	var progress ShutdownProgress
	if err := progress.StopAllForShutdown(short); !errors.Is(err, context.DeadlineExceeded) || p.GetStatus() != common.StatusRunning {
		t.Fatalf("pending data should prevent a clean stop: %v", err)
	}
	last := progress.Snapshot()
	if last.Stage != "draining" || last.Queues["pending"] != 1 {
		t.Fatalf("missing timeout diagnostics: %+v", last)
	}
	<-ch
	if err := progress.StopAllForShutdown(t.Context()); err != nil || p.GetStatus() != common.StatusStopped {
		t.Fatalf("stop after drain: %v", err)
	}
	if progress.Snapshot().Stage != "stopping_services" || last.Queues["pending"] != 1 {
		t.Fatal("progress must advance without changing earlier snapshots")
	}
	if err := p.Start(true); err == nil || p.GetStatus() != common.StatusStopped {
		t.Fatal("start admitted during shutdown")
	}
}

func TestShutdownWaitsForRulesetDelivery(t *testing.T) {
	const pns = "INPUT.shutdown.RULESET.drain"
	rs, err := rules_engine.NewRuleset("", `<root type="DETECTION" name="Drain"><rule id="hit" name="Hit"><check type="EQU" field="event">match</check></rule></root>`, "drain")
	if err != nil {
		t.Fatal(err)
	}
	in := make(chan map[string]interface{}, 1)
	out := make(chan map[string]interface{})
	rs.UpStream[pns] = &in
	rs.SetDownstream("out", &out)
	if err := rs.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = rs.StopForTesting(2 * time.Second) })
	work := pendingWork{rulesets: map[*rules_engine.Ruleset]string{rs: pns}}
	in <- map[string]interface{}{"event": "match"}
	deadline := time.Now().Add(2 * time.Second)
	for rs.GetRunningTaskCount() == 0 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	var progress ShutdownProgress
	if err := work.waitWithProgress(ctx, &progress); !errors.Is(err, context.DeadlineExceeded) || progress.Snapshot().Rulesets[pns] != 1 {
		t.Fatalf("missing blocked send: %v, %+v", err, progress.Snapshot())
	}
	assertRuleHit(t, out, "drain.hit")
	// The pool worker is still alive, but the event is no longer in flight.
	idle, done := context.WithTimeout(t.Context(), 500*time.Millisecond)
	defer done()
	if err := work.wait(idle); err != nil || rs.GetRunningTaskCount() != 0 {
		t.Fatalf("idle worker counted as pending work: %v", err)
	}
}
