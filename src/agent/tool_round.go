package agent

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// One run owns all its history. Only explicitly read-only plugins and reference
// skills are eligible for parallelism and reuse. A write separates read batches.
type toolRun struct {
	agent        *Agent
	id           string
	allowed      map[string]bool
	reads        map[[32]byte]*AgentTraceStep
	actions      map[[32]byte]bool
	lastFailures map[string]bool
}

func (a *Agent) newToolRun(id string, defs []ToolDefinition) *toolRun {
	run := &toolRun{
		agent: a, id: id,
		allowed: make(map[string]bool, len(defs)),
		reads:   make(map[[32]byte]*AgentTraceStep),
		actions: make(map[[32]byte]bool),
	}
	for _, def := range defs {
		name := def.Function.Name
		run.allowed[name] = (strings.HasPrefix(name, "skill__") && strings.HasSuffix(name, "__get_reference")) ||
			(strings.HasPrefix(name, "tool_") && slices.Contains(a.Config.ReadOnlyTools, strings.TrimPrefix(name, "tool_")))
	}
	return run
}

func toolKey(call ToolCall) [32]byte {
	args := call.Function.Arguments
	if strings.TrimSpace(args) == "" {
		args = "{}"
	}
	if json.Valid([]byte(args)) {
		// Sort nested object keys without losing precision on integer IDs.
		var value any
		decoder := json.NewDecoder(strings.NewReader(args))
		decoder.UseNumber()
		if decoder.Decode(&value) == nil {
			normalized, _ := json.Marshal(value)
			args = string(normalized)
		}
	}
	return sha256.Sum256([]byte(call.Function.Name + "\x00" + args))
}

func truncateText(text string, limit int) string {
	if len(text) <= limit {
		return text
	}
	const suffix = "…[truncated]"
	if limit < len(suffix) {
		return strings.Repeat(".", limit)
	}
	end := limit - len(suffix)
	for end > 0 && !utf8.RuneStart(text[end]) {
		end--
	}
	return text[:end] + suffix
}

func (run *toolRun) invoke(ctx context.Context, call ToolCall) (string, error) {
	a, runID := run.agent, run.id
	if a.Config.ToolTimeout != "" {
		timeout, _ := time.ParseDuration(a.Config.ToolTimeout)
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}
	select {
	case <-ctx.Done():
		return "", ctx.Err()
	case a.toolSlots <- struct{}{}:
	}
	type response struct {
		text string
		err  error
	}
	done := make(chan response, 1)
	go func() {
		defer func() {
			<-a.toolSlots
			if r := recover(); r != nil {
				done <- response{err: fmt.Errorf("tool panic: %v", r)}
			}
		}()
		if err := ctx.Err(); err != nil {
			done <- response{err: err}
			return
		}
		result, err := a.executeFunctionCall(ctx, call, runID)
		done <- response{result, err}
	}()
	select {
	case <-ctx.Done():
		return "", ctx.Err()
	case result := <-done:
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return result.text, result.err
	}
}

func (run *toolRun) call(ctx context.Context, call ToolCall, step *AgentTraceStep) {
	start := time.Now()
	result, err := run.invoke(ctx, call)
	step.DurationMS = traceDurationMS(start)
	if err == nil {
		step.Result = result
	} else if errors.Is(err, context.DeadlineExceeded) {
		step.TimedOut = true
		step.Error = "tool timeout; outcome unknown"
	} else {
		step.Error = err.Error()
	}
}

func (run *toolRun) execute(ctx context.Context, round int, calls []ToolCall) ([]AgentTraceStep, string) {
	steps := make([]AgentTraceStep, len(calls))
	cfg := run.agent.Config
	var timedOut bool
	progress := false
	failures := make(map[string]bool)
	for i := 0; i < len(calls); {
		end := i + 1
		readOnly := run.allowed[calls[i].Function.Name]
		if readOnly {
			for end < len(calls) && run.allowed[calls[end].Function.Name] && end-i < int(cfg.ToolConcurrency) {
				end++
			}
		}
		// Reserve duplicate keys before starting workers. Each worker owns one row.
		var wg sync.WaitGroup
		keys := make([][32]byte, end-i)
		reuse := make([]*AgentTraceStep, end-i)
		for j := i; j < end; j++ {
			call := calls[j]
			name := call.Function.Name
			step := &steps[j]
			*step = AgentTraceStep{Type: "tool", Round: round, At: time.Now().UTC().Format(time.RFC3339Nano),
				ToolCallID: call.ID, ToolKind: toolKindFromName(name), ToolName: name, Arguments: call.Function.Arguments}
			key := toolKey(call)
			keys[j-i] = key
			_, allowed := run.allowed[name]
			switch {
			case ctx.Err() != nil:
				step.Skipped = true
				step.Error = ctx.Err().Error()
			case timedOut:
				step.Skipped = true
				step.Error = "skipped after tool timeout"
			case !allowed:
				step.Error = fmt.Sprintf("tool %q is not enabled for this agent", name)
			case run.actions[key]:
				step.Skipped = true
				step.Error = "duplicate action skipped; check the earlier tool result"
			case run.reads[key] != nil:
				reuse[j-i] = run.reads[key]
			default:
				if readOnly {
					run.reads[key] = step
				} else {
					clear(run.reads)
					run.actions[key] = true
				}
				if end == i+1 {
					run.call(ctx, call, step)
				} else {
					wg.Go(func() { run.call(ctx, call, step) })
				}
			}
		}
		wg.Wait()
		for j := i; j < end; j++ {
			step := &steps[j]
			if prior := reuse[j-i]; prior != nil {
				step.Reused = true
				step.Result, step.Error, step.Truncated = prior.Result, prior.Error, prior.Truncated
				step.TimedOut = prior.TimedOut
				continue
			}
			if step.Error != "" {
				if step.TimedOut {
					timedOut = true
				}
				step.Result = jsonError(step.Error)
				fingerprint := step.ToolName + "\x00" + step.Error
				failures[fingerprint] = true
				if !run.lastFailures[fingerprint] && !step.Skipped {
					progress = true
				}
				if readOnly {
					delete(run.reads, keys[j-i])
				}
			} else {
				progress = true
			}
			if n := cfg.MaxToolResultBytes; n > 0 && len(step.Result) > n {
				step.Result = truncateText(step.Result, n)
				step.Error = truncateText(step.Error, n)
				step.Truncated = true
			}
		}
		i = end
	}
	run.lastFailures = failures
	if timedOut {
		return steps, "tool_timeout"
	}
	if !progress {
		return steps, "no_progress"
	}
	return steps, ""
}
