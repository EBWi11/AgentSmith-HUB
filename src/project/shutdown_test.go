package project

import (
	"context"
	"errors"
	"testing"
	"time"

	"AgentSmith-HUB/common"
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
	if single.busy() || !all.busy() {
		t.Fatal("only process shutdown should drain shared queues")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()
	if !errors.Is(all.wait(ctx), context.DeadlineExceeded) {
		t.Fatal("reported success with a pending message")
	}
	<-ch
	if all.busy() {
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
	if err := StopAllForShutdown(short); !errors.Is(err, context.DeadlineExceeded) || p.GetStatus() != common.StatusRunning {
		t.Fatalf("pending data should prevent a clean stop: %v", err)
	}
	<-ch
	if err := StopAllForShutdown(t.Context()); err != nil || p.GetStatus() != common.StatusStopped {
		t.Fatalf("stop after drain: %v", err)
	}
	if err := p.Start(true); err == nil || p.GetStatus() != common.StatusStopped {
		t.Fatal("start admitted during shutdown")
	}
}
