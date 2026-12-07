package api

import (
	"AgentSmith-HUB/agent"
	"testing"
)

func TestNewAgentDataUsesLuna(t *testing.T) {
	a, err := agent.NewAgent("", NewAgentData, "test-agent")
	if err != nil {
		t.Fatal(err)
	}
	if a.Config.Model != "gpt-6-luna" || a.Config.Temperature != 0 || a.Config.TokenLimitParam != "" {
		t.Fatalf("unexpected model options in new agent template: model=%q temperature=%v token_limit_param=%q",
			a.Config.Model, a.Config.Temperature, a.Config.TokenLimitParam)
	}
}
