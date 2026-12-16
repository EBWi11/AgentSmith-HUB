package agent

import (
	"AgentSmith-HUB/common"
	"AgentSmith-HUB/plugin"
	"AgentSmith-HUB/skill"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"
)

func loopAgent(t *testing.T, cfg string) *Agent {
	t.Helper()
	a, err := NewAgent("", "system_prompt: review\nmodel: test\n"+cfg, "review")
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func TestLoopConfiguration(t *testing.T) {
	a := loopAgent(t, "")
	if a.Config.ToolConcurrency != 1 || !*a.Config.ForceFinal || *a.Config.MaxRetries != 1 || a.Config.Timeout != "60s" || a.Config.MaxRounds != 5 {
		t.Fatalf("defaults: %+v", a.Config)
	}
	for _, field := range []string{
		"tool_timeout: -1s", "tool_timeout: bad", "tool_concurrency: 0", "tool_concurrency: 1.5", "tool_concurrency: 33", "max_retries: -1", "max_retries: 4", "max_total_tokens: -1", "max_context_bytes: -1", "max_tool_result_bytes: -1",
		"read_only_tools: [addRule]", "read_only_tools: [suppressOnce]", "read_only_tools: [suppress]",
		"output_schema: {type: array}", "output_schema: {type: object, properties: {x: {type: invalid}}}", "output_schema: {$ref: 'file:///not-a-schema'}", "output_schema: {$ref: 'https://example.invalid/a'}",
	} {
		if err := Verify("", "system_prompt: ok\n"+field); err == nil {
			t.Errorf("accepted %s", field)
		}
	}
	a = loopAgent(t, "concurrency: 3\ntool_concurrency: 2\nmax_retries: 0\nforce_final: false\noutput_schema: {type: object, required: [x], properties: {x: {type: integer, minimum: 3}}}")
	clone, err := NewFromExisting(a, "node")
	if err != nil {
		t.Fatal(err)
	}
	if cap(clone.toolSlots) != 6 || clone.toolSlots == a.toolSlots || *clone.Config.MaxRetries != 0 || *clone.Config.ForceFinal {
		t.Fatal("clone lost overrides")
	}
	if _, err = clone.validateOutput(`{"x":2}`); err == nil {
		t.Fatal("schema lost in clone")
	}
	if _, err = clone.validateOutput(`{"x":3}`); err != nil {
		t.Fatal(err)
	}
}

type chatInput struct {
	Tools    []ToolDefinition `json:"tools"`
	Messages []Message        `json:"messages"`
	Limit    int              `json:"max_tokens"`
}
type reply struct {
	content string
	calls   []ToolCall
	status  int
	noUsage bool
}

// Exercise the real request/response codec and retry path with a local provider.
func scriptChat(t *testing.T, script ...reply) func() []chatInput {
	t.Helper()
	var mu sync.Mutex
	var requests []chatInput
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var in chatInput
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			t.Error(err)
		}
		mu.Lock()
		n := len(requests)
		requests = append(requests, in)
		mu.Unlock()
		if n >= len(script) {
			t.Errorf("unexpected LLM request %d", n+1)
			w.WriteHeader(400)
			return
		}
		out := script[n]
		if out.status != 0 {
			w.Header().Set("Retry-After", "0")
			w.WriteHeader(out.status)
			return
		}
		payload := map[string]any{"choices": []any{map[string]any{"message": Message{Role: "assistant", Content: out.content, ToolCalls: out.calls}}}}
		if !out.noUsage {
			payload["usage"] = map[string]any{"prompt_tokens": 8, "completion_tokens": 2, "prompt_tokens_details": map[string]int{"cached_tokens": 4}}
		}
		if err := json.NewEncoder(w).Encode(payload); err != nil {
			t.Error(err)
		}
	}))
	old := common.Config
	common.Config = &common.HubConfig{LLMApiKey: "test", LLMBaseURL: server.URL}
	t.Cleanup(func() { server.Close(); common.Config = old })
	return func() []chatInput { mu.Lock(); defer mu.Unlock(); return append([]chatInput(nil), requests...) }
}

func tool(id, name, args string) ToolCall {
	c := ToolCall{ID: id, Type: "function"}
	c.Function.Name, c.Function.Arguments = name, args
	return c
}

func reviewOutput(result map[string]any) map[string]any {
	return result["llm"].(map[string]any)["review"].(map[string]any)
}

func TestFinalTurnAndBudget(t *testing.T) {
	call := tool("1", "tool_base64Encode", `{"input":"abc"}`)
	requests := scriptChat(t, reply{calls: []ToolCall{call}}, reply{status: 429}, reply{content: `{"ok":true}`})
	a := loopAgent(t, "tools: [base64Encode]\nmax_rounds: 2\nmax_total_tokens: 20")
	result, trace := a.ProcessMessageWithTrace(map[string]any{"k": "v"})
	req := requests()
	if len(req) != 3 || len(trace) != 3 || reviewOutput(result)["ok"] != true {
		t.Fatalf("%v %v", result, trace)
	}
	if len(req[0].Tools) != 1 || req[0].Limit != 20 || req[1].Limit != 10 || len(req[1].Tools) != 0 || len(req[2].Tools) != 0 {
		t.Fatalf("%+v", req)
	}
	for _, r := range req[1:] {
		if len(r.Messages) != 5 || r.Messages[3].ToolCallID != "1" || !strings.Contains(r.Messages[3].Content, "YWJj") || r.Messages[4].Content != finalInstruction {
			t.Fatalf("bad final request: %+v", r)
		}
	}
	last := trace[2]
	if last.FinalReason != "round_limit" || last.Retries != 1 || last.Usage.Total != 10 || last.Usage.PromptDetails.Cached != 4 || len(last.InputMessages) != 4 {
		t.Fatalf("%+v", last)
	}
}

func TestLoopTermination(t *testing.T) {
	call := reply{calls: []ToolCall{tool("1", "tool_now", "{}")}}
	ok := reply{content: `{"ok":true}`}
	for _, tc := range []struct {
		name, cfg         string
		replies           []reply
		wantError, reason string
	}{
		{"legacy last round", "max_rounds: 1\nforce_final: false", []reply{call}, "max ReAct", ""},
		{"no tools in final", "max_rounds: 1", []reply{call}, "tool-free", "round_limit"},
		{"same action", "", []reply{call, call, ok}, "", "no_progress"},
		{"no usage", "max_total_tokens: 10", []reply{{content: "{}", noUsage: true}}, "requires provider usage", ""},
		{"over budget", "max_total_tokens: 9", []reply{call}, "exceeded", ""},
		{"exact budget", "max_total_tokens: 10", []reply{call}, "exhausted", ""},
		{"retry off", "max_retries: 0", []reply{{status: 429}}, "429", ""},
		{"retry cap", "", []reply{{status: 503}, {status: 503}}, "503", ""},
		{"non retryable", "", []reply{{status: 400}}, "400", ""},
		{"invalid response", "", []reply{{content: "not json"}, {content: "still bad"}}, "parsed as JSON", "output_repair"},
		{"cannot repair", "max_rounds: 1", []reply{{content: "not json"}}, "parsed as JSON", ""},
		{"context too large", "max_context_bytes: 1", nil, "max_context_bytes", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			requests := scriptChat(t, tc.replies...)
			a := loopAgent(t, "tools: [now]\n"+tc.cfg)
			result, trace := a.processMessageWithTrace(map[string]any{}, nil, "production")
			out := reviewOutput(result)
			if len(requests()) != len(tc.replies) || tc.wantError != "" && !strings.Contains(fmt.Sprint(out["error"]), tc.wantError) || tc.wantError == "" && out["ok"] != true || out["_no_forward"] != nil {
				t.Fatalf("result %v trace %+v", result, trace)
			}
			for _, step := range trace {
				if step.InputMessages != nil {
					t.Fatal("production trace copied conversation")
				}
				if step.Type == "tool" && tc.name != "same action" && tc.name != "legacy last round" {
					t.Fatal("unexpected tool execution")
				}
			}
			if tc.reason != "" && trace[len(trace)-1].FinalReason != tc.reason {
				t.Fatalf("wrong stop reason: %+v", trace)
			}
			if tc.name == "same action" && !trace[3].Skipped {
				t.Fatal("duplicate write replayed")
			}
		})
	}
}

func TestOutputSchemaRepair(t *testing.T) {
	requests := scriptChat(t, reply{content: `{"score":-1}`}, reply{content: `{"score":3}`})
	a := loopAgent(t, "tools: [now]\noutput_schema: {type: object, required: [score], properties: {score: {type: integer, minimum: 0}}, additionalProperties: false}")
	result, trace := a.ProcessMessageWithTrace(nil)
	if reviewOutput(result)["score"] != float64(3) || len(trace) != 2 || trace[0].Error == "" || trace[1].FinalReason != "output_repair" {
		t.Fatalf("%v %+v", result, trace)
	}
	req := requests()
	if !strings.Contains(req[0].Messages[0].Content, "minimum") || len(req[1].Tools) != 0 || !strings.Contains(req[1].Messages[3].Content, "output_schema") {
		t.Fatalf("%+v", req)
	}
	for _, s := range []string{`[{"score":1}]`, `{"score":1,"x":3}`, "null"} {
		if _, err := a.validateOutput(s); err == nil {
			t.Errorf("accepted %s", s)
		}
	}
	if got := parseOutputMessage(`text [{"brace":"}"}] trailing`); got["brace"] != "}" {
		t.Fatalf("legacy parsing: %v", got)
	}
}

func TestContextCompression(t *testing.T) {
	pair := func(id string) []Message {
		return []Message{{Role: "assistant", ToolCalls: []ToolCall{tool(id, "tool_x", "{}")}}, ToolResultMessage(id, "result")}
	}
	base := []Message{{Role: "system", Content: "sys"}, {Role: "user", Content: "event"}}
	history := append(append(base, pair("old")...), pair("last")...)
	history = append(history, Message{Role: "user", Content: finalInstruction})
	required, _ := json.Marshal(append(base, history[4:]...))
	got, compacted, err := limitConversation(history, len(required))
	data, _ := json.Marshal(got)
	if err != nil || !compacted || string(data) != string(required) {
		t.Fatalf("%s %v", data, err)
	}
	if _, _, err = limitConversation(got, len(required)-1); err == nil {
		t.Fatal("silently dropped required evidence")
	}
	for i := 1; i < 40; i++ {
		s := truncateText(strings.Repeat("测试", 10), i)
		if len(s) > i || !utf8.ValidString(s) {
			t.Errorf("limit %d: %q", i, s)
		}
	}
}

func TestRetryPolicy(t *testing.T) {
	for _, status := range []int{429, 500, 502, 503, 504} {
		if delay, retry := retryDelay(&chatHTTPError{status: status, retryAfter: "2"}, 0); !retry || delay != 2*time.Second {
			t.Errorf("HTTP %d: %v", status, delay)
		}
	}
	if _, retry := retryDelay(context.Canceled, 0); retry {
		t.Fatal("canceled requests must not retry")
	}
}

func TestShippedAlertReviewer(t *testing.T) {
	sk, err := skill.NewSkill("../../config/skill/hub_ruleset_expert.yaml", "", "hub_ruleset_expert")
	if err != nil {
		t.Fatal(err)
	}
	old := SkillResolver
	t.Cleanup(func() { SkillResolver = old })
	SkillResolver = func(id string) (*skill.Skill, bool) { return sk, id == sk.Id }
	a, err := NewAgent("../../config/agent/alert_reviewer.yaml", "", "review")
	if err != nil {
		t.Fatal(err)
	}
	const ref = "skill__hub_ruleset_expert__get_reference"
	requests := scriptChat(t,
		reply{calls: []ToolCall{tool("1", ref, "{}"), tool("2", "tool_getConfig", `{"componentType":"input"}`)}},
		reply{calls: []ToolCall{tool("3", ref, "{}")}},
		reply{content: `{"llm_confidence":0.5}`})
	result, trace := a.ProcessMessageWithTrace(map[string]any{"event": "fixture"})
	if len(trace) != 6 || trace[1].Result != sk.SkillConfig.Content || !strings.Contains(trace[2].Error, "not enabled") || !trace[4].Reused || trace[5].FinalReason != "no_progress" || reviewOutput(result)["llm_confidence"] != 0.5 {
		t.Fatalf("unexpected reviewer trace length %d, output %v", len(trace), result)
	}
	req := requests()
	if len(req[0].Tools) != 2 || len(req[2].Tools) != 0 || req[2].Messages[6].ToolCallID != "3" {
		t.Fatal("tool scope or reply IDs changed")
	}
}

func TestRetryNeverReplaysAction(t *testing.T) {
	p, ok := plugin.GetPlugin("now")
	if !ok {
		t.Fatal("missing builtin")
	}
	p.GetSuccessIncrementAndUpdate()
	call := tool("a", "tool_now", "{}")
	req := scriptChat(t, reply{calls: []ToolCall{call}}, reply{status: 503}, reply{calls: []ToolCall{call}}, reply{content: "{}"})
	a := loopAgent(t, "tools: [now]")
	_, trace := a.ProcessMessageWithTrace(nil)
	if len(req()) != 4 || len(trace) != 5 || trace[2].Retries != 1 || !trace[3].Skipped || p.GetSuccessIncrementAndUpdate() != 1 {
		t.Fatalf("action replayed or wrong retries: %+v", trace)
	}
}

func TestPluginArgumentHandling(t *testing.T) {
	if _, err := executePlugin(t.Context(), "getConfig", map[string]any{"componentType": "ruleset"}); err != nil {
		t.Fatal(err)
	}
	for _, args := range []map[string]any{{"autoApply": "false"}, {"auto_apply": false}, {"autoApply": nil}} {
		if _, err := executePlugin(t.Context(), "addRule", args); err == nil || !strings.Contains(err.Error(), "auto") {
			t.Fatalf("unsafe args %v: %v", args, err)
		}
	}
}
