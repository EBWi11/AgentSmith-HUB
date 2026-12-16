package agent

import (
	"AgentSmith-HUB/common"
	"AgentSmith-HUB/local_plugin/add_rule"
	"AgentSmith-HUB/logger"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"time"
)

// AgentTraceStep is one row in the persisted agent trace (Agent Logs / test API).
// type "llm" = one model turn (request messages only for standalone tests).
// type "tool" = one requested tool, including skipped or reused calls.
type AgentTraceStep struct {
	Type       string   `json:"type"` // "llm" | "tool"
	Round      int      `json:"round"`
	At         string   `json:"at,omitempty"` // RFC3339Nano timestamp
	DurationMS *float64 `json:"duration_ms,omitempty"`

	// --- type == "llm" ---
	Usage            *TokenUsage         `json:"usage,omitempty"`
	Retries          int                 `json:"retries,omitempty"`
	FinalReason      string              `json:"final_reason,omitempty"`
	Compacted        bool                `json:"compacted,omitempty"`
	Model            string              `json:"model,omitempty"`
	InputMessages    []Message           `json:"input_messages,omitempty"`
	OutputContent    string              `json:"output_content,omitempty"`
	OutputToolCalls  []ToolCallTraceItem `json:"output_tool_calls,omitempty"`
	ReasoningContent string              `json:"reasoning_content,omitempty"`
	ThinkingBlocks   json.RawMessage     `json:"thinking_blocks,omitempty"`
	Error            string              `json:"error,omitempty"`

	// --- type == "tool" ---
	Reused     bool   `json:"reused,omitempty"`
	Skipped    bool   `json:"skipped,omitempty"`
	Truncated  bool   `json:"truncated,omitempty"`
	TimedOut   bool   `json:"timed_out,omitempty"`
	ToolCallID string `json:"tool_call_id,omitempty"`
	ToolKind   string `json:"tool_kind,omitempty"` // "skill" | "plugin" | "tool"
	ToolName   string `json:"tool_name,omitempty"`
	Arguments  string `json:"arguments,omitempty"`
	Result     string `json:"result,omitempty"`

	// Legacy (older logs): role "assistant" | "tool" without type "llm"
	Role      string              `json:"role,omitempty"`
	Content   string              `json:"content,omitempty"`
	ToolCalls []ToolCallTraceItem `json:"tool_calls,omitempty"`
}

// ToolCallTraceItem is one tool call proposed by the model (in llm output or legacy assistant step).
type ToolCallTraceItem struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

func cloneMessagesForTrace(msgs []Message) []Message {
	if len(msgs) == 0 {
		return nil
	}
	// Keep trace concise: do not include system prompt in per-call input snapshot.
	filtered := make([]Message, 0, len(msgs))
	for _, m := range msgs {
		if strings.EqualFold(strings.TrimSpace(m.Role), "system") {
			continue
		}
		filtered = append(filtered, m)
	}
	data, err := json.Marshal(filtered)
	if err != nil {
		return nil
	}
	var out []Message
	if err := json.Unmarshal(data, &out); err != nil {
		return nil
	}
	return out
}

func toolKindFromName(name string) string {
	n := strings.TrimSpace(name)
	switch {
	case strings.HasPrefix(n, "skill__"):
		return "skill"
	case strings.HasPrefix(n, "tool_"):
		return "plugin"
	default:
		return "tool"
	}
}

func newLLMTraceStep(round int, model string, input []Message, resp *ChatResult, callErr error) AgentTraceStep {
	step := AgentTraceStep{
		Type:          "llm",
		Round:         round,
		At:            time.Now().UTC().Format(time.RFC3339Nano),
		Model:         model,
		InputMessages: input,
	}
	if callErr != nil {
		step.Error = callErr.Error()
		return step
	}
	if resp == nil {
		return step
	}
	step.Usage = resp.Usage
	step.OutputContent = resp.Content
	step.ReasoningContent = resp.ReasoningContent
	step.ThinkingBlocks = resp.ThinkingBlocks
	if len(resp.ToolCalls) > 0 {
		step.OutputToolCalls = make([]ToolCallTraceItem, 0, len(resp.ToolCalls))
		for _, c := range resp.ToolCalls {
			step.OutputToolCalls = append(step.OutputToolCalls, ToolCallTraceItem{
				ID:        c.ID,
				Name:      c.Function.Name,
				Arguments: c.Function.Arguments,
			})
		}
	}
	return step
}

// Start launches the configured number of workers on each upstream channel.
// A Project provides one input channel per Agent instance.
func (a *Agent) Start() error {
	return a.start(false)
}

func (a *Agent) StartForTesting() error {
	return a.start(true)
}

func (a *Agent) start(testing bool) error {
	if err := a.reconcileBeforeStart(); err != nil {
		return err
	}
	if a.Status == common.StatusRunning {
		logger.Info("Agent already running; start request is a no-op", "id", a.Id)
		return nil
	}

	a.Err = nil
	a.SetStatus(common.StatusStarting, nil)

	a.testing = testing
	a.stopChan = make(chan struct{})
	stop := a.stopChan
	if !testing {
		a.sampler = common.GetSampler(a.Id)
	}

	concurrency := int(max(1, a.Config.Concurrency))
	for _, upstream := range a.UpStream {
		for range concurrency {
			a.wg.Go(func() { a.runWorker(stop, *upstream) })
		}
	}

	a.SetStatus(common.StatusRunning, nil)
	logger.Info("Agent started", "id", a.Id, "model", a.Config.Model,
		"concurrency", concurrency, "skills", len(a.skills), "tools", len(a.toolDefs))
	return nil
}

func (a *Agent) runWorker(stop <-chan struct{}, upstream <-chan map[string]interface{}) {
	for {
		interrupt, entered := a.work.Enter(stop)
		if !entered {
			return
		}
		select {
		case <-stop:
			a.work.Leave()
			return
		case <-interrupt:
			a.work.Leave()
		case msg, ok := <-upstream:
			if !ok {
				a.work.Leave()
				return
			}
			func() {
				defer a.work.Leave()
				a.inFlight.Add(1)
				defer a.inFlight.Add(-1)
				if a.testPipeline != nil {
					defer a.testPipeline.Done()
				}
				a.processAndForward(stop, msg)
			}()
		}
	}
}

func (a *Agent) processAndForward(stop <-chan struct{}, msg map[string]interface{}) {
	if msg == nil {
		logger.Error("Agent received nil message, skipping", "agent", a.Id,
			"project_id", a.ProjectID, "project_node_sequence", a.ProjectNodeSequence)
		return
	}

	// Snapshot original message for logging before it is mutated.
	origJSON := formatMessageAsJSON(msg)

	start := time.Now()
	runID := common.NewUUID()
	result, trace := a.processMessageWithTrace(msg, stop, runID)
	elapsedNs := time.Since(start).Nanoseconds()
	durationMS := float64(elapsedNs) / 1e6
	atomic.AddUint64(&a.processTotal, 1)
	atomic.AddUint64(&a.processLatencyNs, uint64(elapsedNs))
	// Record per-agent daily statistics in Redis for cluster-wide aggregation.
	_ = common.IncrementAgentDailyStats(a.Id, uint64(elapsedNs))

	var errStr string
	var noForward, noOriginalData bool
	if topLLM, ok := result["llm"].(map[string]interface{}); ok {
		if agentLLM, ok := topLLM[a.Id].(map[string]interface{}); ok {
			agentLLM["processing_time_ms"] = durationMS
			errStr, _ = agentLLM["error"].(string)
			noForward, _ = agentLLM["_no_forward"].(bool)
			noOriginalData, _ = agentLLM["_no_oridata"].(bool)
		}
	}
	if noOriginalData {
		result = map[string]interface{}{"llm": result["llm"]}
	}
	delivery := "pipeline"
	if noForward {
		delivery = "suppressed"
	}

	var traceJSON string
	if len(trace) > 0 {
		if data, err := json.Marshal(trace); err == nil {
			traceJSON = string(data)
		}
	}

	if err := common.WriteAgentLogToRedis(common.AgentLogEntry{
		ID:                  runID,
		Timestamp:           time.Now(),
		NodeID:              common.GetNodeID(),
		AgentID:             a.Id,
		ProjectID:           a.ProjectID,
		ProjectNodeSequence: a.ProjectNodeSequence,
		IsTest:              a.testPipeline != nil,
		DurationMS:          &durationMS,
		Delivery:            delivery,
		RawInput:            origJSON,
		RawOutput:           formatMessageAsJSON(result),
		Trace:               traceJSON,
		Error:               errStr,
	}); err != nil {
		logger.Warn("Unable to persist agent run", "agent", a.Id, "run_id", runID, "error", err)
	} else if errStr != "" && a.testPipeline == nil {
		logger.Error("Agent run failed", "agent", a.Id, "run_id", runID, "error", errStr,
			"project_id", a.ProjectID, "project_node_sequence", a.ProjectNodeSequence)
	}

	if a.sampler != nil {
		a.sampler.Sample(result, a.ProjectNodeSequence)
	}

	// If _no_forward is set, stop after sampling and metrics.
	if noForward {
		return
	}

	a.forwardDownstream(stop, result)
}

// Stop gracefully stops the agent. Safe to call even if Start was never called.
func (a *Agent) Stop() error {
	return a.StopWithTimeout(30 * time.Second)
}

func (a *Agent) PauseProcessing(ctx context.Context) (func(), error) {
	return a.work.Pause(ctx)
}

func (a *Agent) StopAfterReload() error {
	return a.Stop()
}

func (a *Agent) StopWithTimeout(timeout time.Duration) error {
	if a.Status == common.StatusStopped && a.stopChan == nil {
		return nil
	}
	if a.Status != common.StatusRunning && a.Status != common.StatusStarting && a.Status != common.StatusError && a.Status != common.StatusStopping {
		logger.Debug("Stopping agent from non-running state", "id", a.Id, "status", a.Status)
	}

	a.SetStatus(common.StatusStopping, nil)
	if a.stopChan != nil {
		select {
		case <-a.stopChan:
		default:
			close(a.stopChan)
		}
	}

	a.cancelActiveProcesses()
	waitDone := make(chan struct{})
	go func() {
		a.wg.Wait()
		close(waitDone)
	}()

	if timeout <= 0 {
		<-waitDone
	} else {
		select {
		case <-waitDone:
		case <-time.After(timeout):
			err := fmt.Errorf("timeout waiting for agent goroutines to finish")
			a.SetStatus(common.StatusError, err)
			return err
		}
	}

	a.stopChan = nil
	a.SetStatus(common.StatusStopped, nil)
	logger.Info("Agent stopped", "id", a.Id)
	return nil
}

func (a *Agent) trackActiveProcess(cancel context.CancelFunc) func() {
	id := atomic.AddUint64(&a.activeSeq, 1)
	atomic.AddInt64(&a.runningTasks, 1)

	a.activeMu.Lock()
	if a.activeCancels == nil {
		a.activeCancels = make(map[uint64]func())
	}
	a.activeCancels[id] = cancel
	a.activeMu.Unlock()

	return func() {
		a.activeMu.Lock()
		delete(a.activeCancels, id)
		a.activeMu.Unlock()
		atomic.AddInt64(&a.runningTasks, -1)
	}
}

func (a *Agent) cancelActiveProcesses() {
	a.activeMu.Lock()
	cancels := make([]func(), 0, len(a.activeCancels))
	for _, cancel := range a.activeCancels {
		cancels = append(cancels, cancel)
	}
	a.activeMu.Unlock()

	for _, cancel := range cancels {
		cancel()
	}
}

func (a *Agent) processMessage(msg map[string]interface{}) map[string]interface{} {
	result, _ := a.ProcessMessageWithTrace(msg)
	return result
}

// ProcessMessageWithTrace runs one message through the agent and returns the result
// plus a full trace: every LLM call (input_messages + model output) and every tool
// execution (arguments + result). The final JSON-only LLM round is included.
func (a *Agent) ProcessMessageWithTrace(msg map[string]interface{}) (result map[string]interface{}, trace []AgentTraceStep) {
	return a.processMessageWithTrace(msg, nil, "")
}

// ProcessMessageWithTraceContext runs one message like ProcessMessageWithTrace
// but ties the run to the caller's context. Manual test runs use it so closing
// the page cancels the LLM calls instead of leaving them alive for the whole
// configured timeout.
func (a *Agent) ProcessMessageWithTraceContext(parentCtx context.Context, msg map[string]interface{}) (result map[string]interface{}, trace []AgentTraceStep) {
	return a.processMessageWithTraceContext(parentCtx, msg, nil, "")
}

func (a *Agent) processMessageWithTrace(msg map[string]interface{}, stop <-chan struct{}, runID string) (result map[string]interface{}, trace []AgentTraceStep) {
	return a.processMessageWithTraceContext(context.Background(), msg, stop, runID)
}

func (a *Agent) processMessageWithTraceContext(parentCtx context.Context, msg map[string]interface{}, stop <-chan struct{}, runID string) (result map[string]interface{}, trace []AgentTraceStep) {
	// A fan-out can deliver this event to several nodes. The Agent owns its copy.
	if msg != nil {
		msg = common.MapDeepCopy(msg)
	}
	if parentCtx == nil {
		parentCtx = context.Background()
	}
	timeout, err := time.ParseDuration(a.Config.Timeout)
	if err != nil {
		timeout = 30 * time.Second
	}
	ctx, cancel := context.WithTimeout(parentCtx, timeout)
	defer cancel()
	untrack := a.trackActiveProcess(cancel)
	defer untrack()
	// Stop closes the channel before cancelling active calls. Catch a stop that
	// raced with this worker registering its call.
	select {
	case <-stop:
		cancel()
	default:
	}

	cfg := a.Config
	system := a.buildEffectiveSystemPrompt()
	if cfg.OutputSchema != nil {
		schema, _ := json.Marshal(cfg.OutputSchema)
		system += "\nReturn one JSON object matching this schema: " + string(schema)
	}
	conversation := []Message{
		{Role: "system", Content: system},
		{Role: "user", Content: formatMessageAsJSON(msg)},
	}
	defs := a.buildAllToolDefinitions()
	var run *toolRun
	if len(defs) != 0 {
		ctx = add_rule.WithCaller(ctx, add_rule.Caller{
			Agent: a.Id, Project: a.ProjectID, RunID: runID,
			Preview: runID == "" || a.testing || a.testPipeline != nil,
		})
		run = a.newToolRun(runID, defs)
	}
	model := effectiveModel(cfg.Model)
	used := 0
	finalReason := ""
	instruction := finalInstruction
	fail := func(err string) (map[string]any, []AgentTraceStep) { return a.attachLlmError(msg, err), trace }
	for round := 1; round <= cfg.MaxRounds; round++ {
		if ctx.Err() != nil {
			return fail(a.contextError(ctx))
		}
		if finalReason == "" && round == cfg.MaxRounds && len(defs) > 0 && cfg.ForceFinal != nil && *cfg.ForceFinal {
			finalReason = "round_limit"
		}
		tools := defs
		if finalReason != "" {
			tools = nil
			conversation = append(conversation, Message{Role: "user", Content: instruction})
		}
		limit := cfg.MaxTokens
		if cfg.MaxTotalTokens > 0 {
			limit = min(limit, cfg.MaxTotalTokens-used)
		}
		var compacted bool
		conversation, compacted, err = limitConversation(conversation, cfg.MaxContextBytes)
		if err != nil {
			return fail(err.Error())
		}
		// Live tests expose request messages. Pipeline logs omit these snapshots.
		var snap []Message
		if runID == "" {
			snap = cloneMessagesForTrace(conversation)
		}
		start := time.Now()
		resp, retries, callErr := cfg.chat(ctx, conversation, tools, limit)
		step := newLLMTraceStep(round, model, snap, resp, callErr)
		step.DurationMS = traceDurationMS(start)
		step.Retries, step.FinalReason, step.Compacted = retries, finalReason, compacted
		trace = append(trace, step)
		if ctx.Err() != nil {
			return fail(a.contextError(ctx))
		}
		if callErr != nil {
			return fail("agent LLM call failed: " + callErr.Error())
		}
		if cfg.MaxTotalTokens > 0 {
			if resp.Usage == nil || resp.Usage.Total <= 0 {
				return fail("max_total_tokens requires provider usage")
			}
			if resp.Usage.Total > cfg.MaxTotalTokens-used {
				return fail("agent token budget exceeded")
			}
			used += resp.Usage.Total
		}
		if len(resp.ToolCalls) == 0 {
			output, parseErr := a.validateOutput(resp.Content)
			if parseErr == nil {
				return a.attachLlmOutput(msg, output), trace
			}
			trace[len(trace)-1].Error = parseErr.Error()
			if round == cfg.MaxRounds || finalReason == "output_repair" {
				return fail(parseErr.Error())
			}
			if cfg.MaxTotalTokens > 0 && used >= cfg.MaxTotalTokens {
				return fail("agent token budget exhausted")
			}
			// Correct the response once, with no tools and within the existing deadline.
			conversation = append(conversation, resp.AssistantMessage())
			instruction = "Correct your previous response. " + truncateText(parseErr.Error(), 1024) + "\n" + finalInstruction
			finalReason = "output_repair"
			continue
		}
		if len(tools) == 0 {
			trace[len(trace)-1].Error = "agent requested tools in a tool-free round"
			return fail(trace[len(trace)-1].Error)
		}
		if cfg.MaxTotalTokens > 0 && used >= cfg.MaxTotalTokens {
			return fail("agent token budget exhausted")
		}
		results, reason := run.execute(ctx, round, resp.ToolCalls)
		trace = append(trace, results...)
		if ctx.Err() != nil {
			return fail(a.contextError(ctx))
		}
		conversation = append(conversation, resp.AssistantMessage())
		for _, result := range results {
			conversation = append(conversation, ToolResultMessage(result.ToolCallID, result.Result))
		}
		finalReason = reason
	}
	return fail("agent max ReAct rounds exceeded")
}

const finalInstruction = "Finish now using the available evidence. Return only the requested JSON object. Do not call tools. Report uncertainty and never claim an action succeeded without confirmation."

func (a *Agent) contextError(ctx context.Context) string {
	if errors.Is(ctx.Err(), context.Canceled) {
		return "agent canceled"
	}
	return "agent timeout after " + a.Config.Timeout
}

func (a *Agent) validateOutput(content string) (map[string]any, error) {
	var output map[string]any
	if a.outputSchema == nil {
		output = parseOutputMessage(content)
	} else {
		if err := json.Unmarshal([]byte(content), &output); err != nil {
			return nil, fmt.Errorf("expected one JSON object: %w", err)
		}
		if err := a.outputSchema.Validate(output); err != nil {
			return nil, fmt.Errorf("output_schema: %w", err)
		}
	}
	if output == nil {
		return nil, errors.New("agent LLM response could not be parsed as JSON")
	}
	return output, nil
}

// Keep the system prompt, inbound event and latest exchange. Older exchanges
// are removed as complete groups so tool_call_ids always have matching replies.
func limitConversation(messages []Message, limit int) ([]Message, bool, error) {
	if limit == 0 {
		return messages, false, nil
	}
	raw, err := json.Marshal(messages)
	if err != nil {
		return nil, false, err
	}
	if len(raw) <= limit {
		return messages, false, nil
	}
	for len(messages) > 2 && messages[2].Role == "assistant" {
		end := 3
		for end < len(messages) && messages[end].Role != "assistant" {
			end++
		}
		if end == len(messages) {
			break
		}
		messages = append(messages[:2], messages[end:]...)
		raw, _ = json.Marshal(messages)
		if len(raw) <= limit {
			return messages, true, nil
		}
	}
	return nil, false, errors.New("agent max_context_bytes exceeded by required messages")
}

func traceDurationMS(start time.Time) *float64 {
	ms := float64(time.Since(start).Nanoseconds()) / 1e6
	return &ms
}

func ensureLlmMap(msg map[string]interface{}) map[string]interface{} {
	if msg == nil {
		return nil
	}
	if existing, ok := msg["llm"].(map[string]interface{}); ok {
		return existing
	}
	llm := make(map[string]interface{})
	msg["llm"] = llm
	return llm
}

func (a *Agent) attachLlmOutput(msg map[string]interface{}, output map[string]interface{}) map[string]interface{} {
	if msg == nil {
		msg = make(map[string]interface{})
	}
	llmMap := make(map[string]interface{}, len(output)+2)
	for k, v := range output {
		llmMap[k] = v
	}
	llmMap["agent"] = a.Id
	ensureLlmMap(msg)[a.Id] = llmMap
	return msg
}

// attachLlmError annotates the message with an llm error block for this agent.
// The message is still forwarded to downstream components so the pipeline continues.
func (a *Agent) attachLlmError(msg map[string]interface{}, errMsg string) map[string]interface{} {
	if msg == nil {
		msg = make(map[string]interface{})
	}

	llm := ensureLlmMap(msg)
	llm[a.Id] = map[string]interface{}{
		"agent": a.Id,
		"error": errMsg,
	}
	return msg
}

func formatMessageAsJSON(msg map[string]interface{}) string {
	data, err := json.Marshal(msg)
	if err != nil {
		return fmt.Sprintf("%v", msg)
	}
	return string(data)
}

// buildEffectiveSystemPrompt appends memory_notes to the system prompt so
// auto-generated memory can influence subsequent agent decisions.
func (a *Agent) buildEffectiveSystemPrompt() string {
	base := strings.TrimSpace(a.Config.SystemPrompt)
	mem := strings.TrimSpace(a.Config.MemoryNotes.String())
	if mem == "" {
		return base
	}
	return base + "\n\nMemory Notes (high priority guidance):\n" + mem
}

func parseOutputMessage(content string) map[string]interface{} {
	content = extractJSON(content)

	var single map[string]interface{}
	if err := json.Unmarshal([]byte(content), &single); err == nil {
		return single
	}

	var arr []map[string]interface{}
	if err := json.Unmarshal([]byte(content), &arr); err == nil && len(arr) > 0 {
		return arr[0]
	}

	return nil
}

// extractJSON tries to extract a JSON object or array from LLM output
// that may contain markdown fences or extra text.
func extractJSON(s string) string {
	start := strings.IndexAny(s, "{[")
	if start == -1 {
		return s
	}
	var raw json.RawMessage
	if err := json.NewDecoder(strings.NewReader(s[start:])).Decode(&raw); err != nil {
		return s
	}
	return string(raw)
}
