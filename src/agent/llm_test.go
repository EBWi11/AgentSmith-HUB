package agent

import (
	"AgentSmith-HUB/common"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestAgentChatCompletionRequest(t *testing.T) {
	previous := common.Config
	t.Cleanup(func() { common.Config = previous })

	for _, tc := range []struct {
		name, yaml, hubModel, wantModel, wantField string
		wantEffort, wantTools, wantTemperature     bool
	}{
		{
			name: "built-in default with tools", wantModel: "gpt-6-luna",
			wantField: "max_completion_tokens", wantEffort: true, wantTools: true,
		},
		{
			name: "configured Luna snapshot", hubModel: "openai/gpt-6-luna-2026-10-01",
			yaml:      "temperature: 0.1\nreasoning_mode: enabled\n",
			wantModel: "openai/gpt-6-luna-2026-10-01", wantField: "max_completion_tokens",
			wantEffort: true, wantTemperature: true,
		},
		{
			name: "legacy configured model", hubModel: "custom-model",
			wantModel: "custom-model", wantField: "max_tokens",
		},
		{
			name: "auto for the GPT-6 family", yaml: "model: openai/gpt-6.1-terra\ntoken_limit_param: auto\n",
			wantModel: "openai/gpt-6.1-terra", wantField: "max_completion_tokens",
		},
		{
			name: "explicit legacy override", yaml: "model: gpt-6-luna\ntoken_limit_param: max_tokens\n",
			wantModel: "gpt-6-luna", wantField: "max_tokens", wantEffort: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var body map[string]any
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Errorf("decode request: %v", err)
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				if body["model"] != tc.wantModel || body[tc.wantField] != float64(256) {
					t.Errorf("expected model %q and %s=256, got %v", tc.wantModel, tc.wantField, body)
				}
				for _, field := range []string{"max_tokens", "max_completion_tokens"} {
					if _, ok := body[field]; ok && field != tc.wantField {
						t.Errorf("unexpected token limit field %q", field)
					}
				}
				if effort, ok := body["reasoning_effort"]; ok != tc.wantEffort || ok && effort != "none" {
					t.Errorf("unexpected reasoning_effort: %v", effort)
				}
				if _, ok := body["thinking"]; ok {
					t.Error("unexpected provider-specific thinking field")
				}
				if _, ok := body["tools"]; ok != tc.wantTools {
					t.Errorf("unexpected tools: %v", body["tools"])
				}
				if temperature, ok := body["temperature"]; ok != tc.wantTemperature || ok && temperature != 0.1 {
					t.Errorf("unexpected temperature: %v", temperature)
				}
				fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","content":"{\"ok\":true}"}}]}`)
			}))
			t.Cleanup(server.Close)
			common.Config = &common.HubConfig{LLMApiKey: "test-key", LLMBaseURL: server.URL, LLMModel: tc.hubModel}
			a, err := NewAgent("", "system_prompt: Report status\nmax_tokens: 256\n"+tc.yaml, "test-agent")
			if err != nil {
				t.Fatal(err)
			}
			if tc.wantTools {
				a.toolDefs = []ToolDefinition{{Type: "function", Function: FunctionDef{Name: "check_status"}}}
			}
			result, _ := a.ProcessMessageWithTrace(map[string]any{"event": "test"})
			llmResult := result["llm"].(map[string]any)[a.Id].(map[string]any)
			if llmResult["ok"] != true {
				t.Fatalf("unexpected agent result: %v", llmResult)
			}
		})
	}
}
