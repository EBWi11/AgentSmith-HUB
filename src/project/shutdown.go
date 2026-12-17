package project

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"time"

	"AgentSmith-HUB/agent"
	"AgentSmith-HUB/common"
	"AgentSmith-HUB/input"
	"AgentSmith-HUB/logger"
	"AgentSmith-HUB/output"
	"AgentSmith-HUB/rules_engine"
)

// ShutdownProgress publishes immutable snapshots. Even if a component hangs,
// the deadline handler can log the last sample without taking project locks.
type ShutdownProgress struct {
	latest atomic.Pointer[ShutdownStatus]
}

type ShutdownStatus struct {
	Stage     string           `json:"stage"`
	Component string           `json:"component,omitempty"`
	Queues    map[string]int   `json:"queued,omitempty"`
	Rulesets  map[string]int   `json:"ruleset_tasks,omitempty"`
	Agents    map[string]int64 `json:"agent_tasks,omitempty"`
	Outputs   map[string]int   `json:"producer_queued,omitempty"`
}

func (s *ShutdownProgress) Snapshot() ShutdownStatus {
	if status := s.latest.Load(); status != nil {
		return *status
	}
	return ShutdownStatus{Stage: "waiting_for_project_lock"}
}

func StopAllForShutdown(ctx context.Context) error {
	return new(ShutdownProgress).StopAllForShutdown(ctx)
}

// StopAllForShutdown keeps shared routes intact until every source has stopped
// and all projects have drained together. Normal single-project stops must
// instead leave shared components running.
func (s *ShutdownProgress) StopAllForShutdown(ctx context.Context) (result error) {
	shuttingDown.Store(true)
	common.ProjectOperationMu.Lock()
	defer common.ProjectOperationMu.Unlock()
	defer func() {
		if r := recover(); r != nil {
			result = errors.Join(result, fmt.Errorf("project shutdown panic: %v", r))
		}
	}()
	if err := ctx.Err(); err != nil {
		return err
	}

	var projects []*Project
	ForEachProject(func(_ string, p *Project) bool {
		switch p.GetStatus() {
		case common.StatusRunning, common.StatusStarting:
			projects = append(projects, p)
		}
		return true
	})

	inputs := make(map[*input.Input]bool)
	var work pendingWork
	for _, p := range projects {
		for _, in := range p.GetProjectInputs() {
			inputs[in] = true
		}
		work.add(p, true)
	}
	for out := range work.outputs {
		out.BeginDrain()
	}
	logger.Info("Stopping inputs before shutdown drain", "projects", len(projects), "inputs", len(inputs), "outputs", len(work.outputs))
	for in := range inputs {
		if err := ctx.Err(); err != nil {
			return errors.Join(result, err)
		}
		s.latest.Store(&ShutdownStatus{Stage: "stopping_input", Component: in.Id})
		if err := in.Stop(); err != nil {
			result = errors.Join(result, fmt.Errorf("input %s: %w", in.Id, err))
		}
	}
	s.latest.Store(work.snapshot())
	logger.Info("Draining pipeline", "progress", s.Snapshot())
	if err := work.waitWithProgress(ctx, s); err != nil {
		s.latest.Store(work.snapshot())
		return errors.Join(result, err)
	}
	logger.Info("Pipeline queues drained, closing projects and flushing outputs")
	for _, p := range projects {
		if ctx.Err() != nil {
			return errors.Join(result, ctx.Err())
		}
		s.latest.Store(&ShutdownStatus{Stage: "closing_project", Component: p.Id})
		if err := p.stop(false, true); err != nil {
			result = errors.Join(result, fmt.Errorf("project %s: %w", p.Id, err))
		}
	}
	if result == nil {
		s.latest.Store(&ShutdownStatus{Stage: "stopping_services"})
	}
	return result
}

// Shared runtimes appear in multiple projects. Count each instance only once.
type pendingWork struct {
	channels map[chan map[string]interface{}]string
	rulesets map[*rules_engine.Ruleset]string
	agents   map[*agent.Agent]string
	outputs  map[*output.Output]string
}

func (w *pendingWork) add(p *Project, includeShared bool) {
	if w.channels == nil {
		w.channels = make(map[chan map[string]interface{}]string)
		w.rulesets = make(map[*rules_engine.Ruleset]string)
		w.agents = make(map[*agent.Agent]string)
		w.outputs = make(map[*output.Output]string)
	}
	include := func(id string) bool { return includeShared || CalculateRefCount(id, p.Id) == 0 }
	for id, ch := range p.runtimeChannelMap() {
		if ch != nil && include(id) {
			w.channels[*ch] = id
		}
	}
	for id, rs := range p.GetProjectRulesets() {
		if include(id) {
			w.rulesets[rs] = id
		}
	}
	for id, a := range p.GetProjectAgents() {
		if include(id) {
			w.agents[a] = id
		}
	}
	if includeShared {
		for id, out := range p.GetProjectOutputs() {
			w.outputs[out] = id
		}
	}
}

func (w *pendingWork) snapshot() *ShutdownStatus {
	status := &ShutdownStatus{
		Stage: "draining", Queues: make(map[string]int), Outputs: make(map[string]int),
		Rulesets: make(map[string]int), Agents: make(map[string]int64),
	}
	for ch, id := range w.channels {
		if n := len(ch); n > 0 {
			status.Queues[id] += n
		}
	}
	for rs, id := range w.rulesets {
		if n := rs.GetRunningTaskCount(); n > 0 {
			status.Rulesets[id] += n
		}
	}
	for a, id := range w.agents {
		if n := a.GetRunningTaskCount(); n > 0 {
			status.Agents[id] += n
		}
	}
	for out, id := range w.outputs {
		if n := out.ProducerQueueDepth(); n > 0 {
			status.Outputs[id] += n
		}
	}
	return status
}

func (s *ShutdownStatus) busy() bool {
	return len(s.Queues)+len(s.Rulesets)+len(s.Agents)+len(s.Outputs) > 0
}

func (w *pendingWork) wait(ctx context.Context) error {
	return w.waitWithProgress(ctx, nil)
}

func (w *pendingWork) waitWithProgress(ctx context.Context, progress *ShutdownProgress) error {
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	var idleSince time.Time
	for {
		// An already-idle project with no channels needs no wait budget.
		status := w.snapshot()
		if progress != nil {
			progress.latest.Store(status)
		}
		if status.busy() {
			idleSince = time.Time{}
		} else if len(w.channels) == 0 || (!idleSince.IsZero() && time.Since(idleSince) >= time.Second) {
			return nil
		} else if idleSince.IsZero() {
			idleSince = time.Now()
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}
