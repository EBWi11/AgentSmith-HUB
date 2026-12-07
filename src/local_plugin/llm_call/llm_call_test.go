package llm_call

import (
	"AgentSmith-HUB/common"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestEvalChatCompletionRequest(t *testing.T) {
	previous := common.Config
	t.Cleanup(func() { common.Config = previous })

	for _, tc := range []struct {
		name, hubModel, model, wantModel, wantField string
		wantEffort                                  bool
	}{
		{"built-in default", "", "", "gpt-6-luna", "max_completion_tokens", true},
		{"global model", "custom-model", "", "custom-model", "max_tokens", false},
		{"explicit model", "custom-model", "openai/gpt-6-luna", "openai/gpt-6-luna", "max_completion_tokens", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var body map[string]any
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Errorf("decode request: %v", err)
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				if body["model"] != tc.wantModel || body[tc.wantField] != float64(2048) {
					t.Errorf("expected model %q and %s=2048, got %v", tc.wantModel, tc.wantField, body)
				}
				if _, legacy := body["max_tokens"]; legacy != (tc.wantField == "max_tokens") {
					t.Errorf("unexpected max_tokens field: %v", body)
				}
				if effort, ok := body["reasoning_effort"]; ok != tc.wantEffort || ok && effort != "none" {
					t.Errorf("unexpected reasoning_effort: %v", effort)
				}
				fmt.Fprint(w, `{"choices":[{"message":{"content":"done"}}]}`)
			}))
			t.Cleanup(server.Close)
			common.Config = &common.HubConfig{LLMApiKey: "test-key", LLMBaseURL: server.URL, LLMModel: tc.hubModel}
			result, ok, err := Eval("Report status", "sample", tc.model)
			if result != "done" || !ok || err != nil {
				t.Fatalf("unexpected plugin result: %v, %t, %v", result, ok, err)
			}
		})
	}
}
