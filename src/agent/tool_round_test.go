package agent

import (
	"AgentSmith-HUB/common"
	"AgentSmith-HUB/local_plugin/llm_call"
	"AgentSmith-HUB/skill"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const referenceName = "skill__test__skill__get_reference"

type testReference func(string) (string, error)

func (f testReference) Name() string        { return "test__skill" }
func (f testReference) Description() string { return "test" }
func (f testReference) Functions() []skill.ToolDefinition {
	return []skill.ToolDefinition{{Type: "function", Function: skill.FunctionDef{Name: "get_reference"}}}
}
func (f testReference) Execute(name string, args map[string]any) (string, error) {
	if name != "get_reference" {
		return "", errors.New("wrong skill function")
	}
	id, _ := args["id"].(string)
	return f(id)
}
func withReference(a *Agent, f testReference) *toolRun {
	a.skills[f.Name()] = newSkillAdapter(f)
	return a.newToolRun("", a.buildAllToolDefinitions())
}

func TestParallelReadsRespectBarriers(t *testing.T) {
	a := loopAgent(t, "tools: [now]\ntool_concurrency: 2")
	started := make(chan string, 4)
	release := make(chan struct{})
	defer func() {
		select {
		case <-release:
		default:
			close(release)
		}
	}()
	run := withReference(a, func(id string) (string, error) {
		started <- id
		if id == "a" {
			<-release
		}
		return id, nil
	})
	calls := []ToolCall{tool("1", referenceName, `{"id":"a"}`), tool("2", referenceName, `{"id":"b"}`), tool("3", "tool_now", "{}"), tool("4", referenceName, `{"id":"a"}`)}
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	done := make(chan []AgentTraceStep, 1)
	go func() { steps, _ := run.execute(ctx, 1, calls); done <- steps }()
	for range 2 {
		select {
		case <-started:
		case <-ctx.Done():
			t.Fatal("independent reads did not overlap")
		}
	}
	close(release)
	steps := <-done
	if steps[0].Result != "a" || steps[1].Result != "b" || steps[2].Error != "" || steps[3].Reused || len(started) != 1 {
		t.Fatalf("order or invalidation: %+v", steps)
	}
	for i, step := range steps {
		if step.ToolCallID != calls[i].ID {
			t.Fatalf("reordered %v", steps)
		}
	}
}

func TestReadReuseAndFailures(t *testing.T) {
	a := loopAgent(t, "tools: [base64Encode]\nread_only_tools: [base64Encode, now]\nmax_tool_result_bytes: 24\ntool_concurrency: 2")
	run := a.newToolRun("", a.buildAllToolDefinitions())
	calls := []ToolCall{tool("1", "tool_base64Encode", `{"input":"test","format":"std"}`), tool("2", "tool_base64Encode", `{ "format": "std", "input": "test" }`)}
	steps, reason := run.execute(t.Context(), 1, calls)
	if steps[0].Error != "" || reason != "" || !steps[0].Truncated || len(steps[0].Result) > 24 || steps[1].Result != steps[0].Result || !steps[1].Reused {
		t.Fatalf("%+v %s", steps, reason)
	}
	if again, reason := run.execute(t.Context(), 2, calls); reason != "no_progress" || !again[0].Reused {
		t.Fatalf("%+v %s", again, reason)
	}
	run = a.newToolRun("", a.buildAllToolDefinitions())
	if next, _ := run.execute(t.Context(), 1, calls); next[0].Reused {
		t.Fatal("cross-event cache")
	}
	invalid := []ToolCall{tool("3", "tool_now", "{}"), tool("4", "tool_base64Encode", "null"), tool("5", "tool_base64Encode", "{}"), tool("6", "skill__other__get_reference", "{}")}
	for round := 1; round <= 2; round++ {
		steps, reason = run.execute(t.Context(), round, invalid)
		for _, step := range steps {
			if step.Error == "" || step.Reused || len(step.Result) > 24 {
				t.Fatalf("unexpected execution or cached failure: %+v", step)
			}
		}
		if !strings.HasPrefix(steps[0].Error, "tool ") || !strings.HasPrefix(steps[1].Error, "invalid") || (round == 2) != (reason == "no_progress") {
			t.Fatalf("%+v %s", steps, reason)
		}
	}
}

func TestToolTimeoutRetainsSlotAndFinalizes(t *testing.T) {
	a := loopAgent(t, "tool_timeout: 100ms\ntools: [now]")
	var count atomic.Int32
	release := make(chan struct{})
	defer close(release)
	withReference(a, func(id string) (string, error) { count.Add(1); <-release; return "late", nil })
	call := tool("1", referenceName, "{}")
	scriptChat(t, reply{calls: []ToolCall{call, tool("2", "tool_now", "{}")}}, reply{content: `{"uncertain":true}`})
	result, trace := a.ProcessMessageWithTrace(nil)
	if reviewOutput(result)["uncertain"] != true || len(trace) != 4 || !trace[1].TimedOut || !trace[2].Skipped || trace[3].FinalReason != "tool_timeout" {
		t.Fatalf("%v %+v", result, trace)
	}
	run := a.newToolRun("", a.buildAllToolDefinitions())
	if _, err := run.invoke(t.Context(), call); !errors.Is(err, context.DeadlineExceeded) || count.Load() != 1 {
		t.Fatalf("unbounded workers: %d %v", count.Load(), err)
	}
}

func TestCancelActiveTool(t *testing.T) {
	a := loopAgent(t, "")
	started, release := make(chan struct{}), make(chan struct{})
	defer close(release)
	withReference(a, func(id string) (string, error) { close(started); <-release; return "", nil })
	scriptChat(t, reply{calls: []ToolCall{tool("1", referenceName, "{}")}})
	done := make(chan map[string]any, 1)
	go func() { result, _ := a.ProcessMessageWithTrace(nil); done <- reviewOutput(result) }()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("tool never started")
	}
	a.cancelActiveProcesses()
	select {
	case out := <-done:
		if out["error"] != "agent canceled" {
			t.Fatal(out)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("stop blocked on legacy tool")
	}
}

func TestHTTPToolCancellation(t *testing.T) {
	started, canceled := make(chan struct{}), make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		close(started)
		select {
		case <-r.Context().Done():
			close(canceled)
		case <-time.After(3 * time.Second):
		}
	}))
	defer server.Close()
	old := common.Config
	defer func() { common.Config = old }()
	common.Config = &common.HubConfig{LLMApiKey: "test", LLMBaseURL: server.URL}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() { _, _, err := llm_call.EvalContext(ctx, "review"); done <- err }()
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("missing request")
	}
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("tool error: %v", err)
	}
	select {
	case <-canceled:
	case <-time.After(time.Second):
		t.Fatal("request not canceled")
	}
}

func TestRuleWritePolicy(t *testing.T) {
	for _, tc := range []struct {
		config string
		count  int
	}{
		{"tools: [addRule]", 1},
		{"tools: [addRule]\nwritable_rulesets: []", 0},
		{"tools: []\nwritable_rulesets: [review]", 0},
	} {
		a := loopAgent(t, tc.config)
		clone, err := NewFromExisting(a, "node")
		if err != nil || a.PluginToolCount() != tc.count || clone.PluginToolCount() != tc.count {
			t.Fatalf("policy %q: %v", tc.config, err)
		}
	}
	a := loopAgent(t, "tools: [addRule]\nwritable_rulesets: [review]\nallow_auto_apply: false")
	schema := a.toolDefs[0].Function.Parameters
	props := schema["properties"].(map[string]any)
	if props["rulesetId"].(map[string]any)["enum"].([]string)[0] != "review" || props["autoApply"].(map[string]any)["enum"].([]bool)[0] {
		t.Fatal(schema)
	}
	for input, want := range map[string]string{
		`{"rulesetId":"other","ruleContent":"unused"}`:                   "not writable",
		`{"rulesetId":"review","ruleContent":"unused","autoApply":true}`: "disabled",
		`{"rulesetId":"review","ruleContent":"unused","autoApply":null}`: "disabled",
	} {
		if _, err := a.executeFunctionCall(t.Context(), tool("one", "tool_addRule", input), "live"); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("input %s: %v", input, err)
		}
	}
}
