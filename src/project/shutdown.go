package project

import (
	"context"
	"errors"
	"fmt"
	"time"

	"AgentSmith-HUB/agent"
	"AgentSmith-HUB/common"
	"AgentSmith-HUB/input"
	"AgentSmith-HUB/rules_engine"
)

// StopAllForShutdown keeps shared routes intact until every source has stopped
// and all projects have drained together. Normal single-project stops must
// instead leave shared components running.
func StopAllForShutdown(ctx context.Context) (result error) {
	shuttingDown.Store(true)
	common.ProjectOperationMu.Lock()
	defer common.ProjectOperationMu.Unlock()
	defer func() {
		if r := recover(); r != nil {
			result = errors.Join(result, fmt.Errorf("project shutdown panic: %v", r))
		}
	}()

	var projects []*Project
	ForEachProject(func(_ string, p *Project) bool {
		switch p.GetStatus() {
		case common.StatusRunning, common.StatusStarting:
			projects = append(projects, p)
		}
		return true
	})

	stopped := make(map[*input.Input]bool)
	var work pendingWork
	for _, p := range projects {
		for _, in := range p.GetProjectInputs() {
			if stopped[in] {
				continue
			}
			stopped[in] = true
			if err := in.Stop(); err != nil {
				result = errors.Join(result, fmt.Errorf("input %s: %w", in.Id, err))
			}
		}
		work.add(p, true)
	}
	if err := work.wait(ctx); err != nil {
		return errors.Join(result, err)
	}
	for _, p := range projects {
		if ctx.Err() != nil {
			return errors.Join(result, ctx.Err())
		}
		if err := p.stop(false, true); err != nil {
			result = errors.Join(result, fmt.Errorf("project %s: %w", p.Id, err))
		}
	}
	return result
}

type pendingWork struct {
	channels []*chan map[string]interface{}
	rulesets []*rules_engine.Ruleset
	agents   []*agent.Agent
}

func (w *pendingWork) add(p *Project, includeShared bool) {
	include := func(id string) bool { return includeShared || CalculateRefCount(id, p.Id) == 0 }
	for id, ch := range p.runtimeChannelMap() {
		if ch != nil && include(id) {
			w.channels = append(w.channels, ch)
		}
	}
	for id, rs := range p.GetProjectRulesets() {
		if include(id) {
			w.rulesets = append(w.rulesets, rs)
		}
	}
	for id, a := range p.GetProjectAgents() {
		if include(id) {
			w.agents = append(w.agents, a)
		}
	}
}

func (w *pendingWork) busy() bool {
	for _, ch := range w.channels {
		if len(*ch) != 0 {
			return true
		}
	}
	for _, rs := range w.rulesets {
		if rs.GetRunningTaskCount() != 0 {
			return true
		}
	}
	for _, a := range w.agents {
		if a.GetRunningTaskCount() != 0 {
			return true
		}
	}
	return false
}

func (w *pendingWork) wait(ctx context.Context) error {
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	var idleSince time.Time
	for {
		if w.busy() {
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
