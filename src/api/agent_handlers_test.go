package api

import (
	"AgentSmith-HUB/agent"
	"AgentSmith-HUB/common"
	"AgentSmith-HUB/plugin"
	"AgentSmith-HUB/project"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"github.com/labstack/echo/v4"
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

func TestGetAgentsIncludesAppliedToolsAndConcurrency(t *testing.T) {
	redisAddr := os.Getenv("HUB_TEST_REDIS_ADDR")
	if redisAddr == "" {
		t.Skip("set HUB_TEST_REDIS_ADDR to a disposable Redis instance")
	}
	if err := common.RedisInit(redisAddr, ""); err != nil {
		t.Fatal(err)
	}
	allTools := 0
	for _, p := range plugin.GetAllPlugins() {
		if p.Err == nil {
			allTools++
		}
	}
	const base = "system_prompt: Analyze events"
	fixtures := []struct {
		id, config         string
		tools, concurrency int
	}{
		{"dashboard-default", base, 0, 1},
		{"dashboard-pinned", base + "\ntools: [isPrivateIP, isPrivateIP, missingTool]\nconcurrency: 4", 1, 4},
		{"dashboard-all", base + "\ntools: all", allTools, 1},
	}
	for _, fixture := range fixtures {
		a, err := agent.NewAgent("", fixture.config, fixture.id)
		if err != nil {
			t.Fatal(err)
		}
		project.SetAgent(fixture.id, a)
		t.Cleanup(func() { project.DeleteAgent(fixture.id) })
	}
	project.SetAgentNew("dashboard-pinned", base+"\ntools: []\nconcurrency: 8")
	project.SetAgentNew("dashboard-draft", base+"\nconcurrency: 2")
	t.Cleanup(func() {
		project.DeleteAgentNew("dashboard-pinned")
		project.DeleteAgentNew("dashboard-draft")
	})
	e := echo.New()
	e.GET("/agents", getAgents)
	res := httptest.NewRecorder()
	e.ServeHTTP(res, httptest.NewRequest(http.MethodGet, "/agents", nil))
	if res.Code != http.StatusOK {
		t.Fatalf("HTTP %d: %s", res.Code, res.Body)
	}
	type summary struct {
		ID          string `json:"id"`
		Tools       *int   `json:"tool_count"`
		Concurrency *int   `json:"concurrency"`
		HasTemp     bool   `json:"hasTemp"`
	}
	var rows []summary
	if err := json.Unmarshal(res.Body.Bytes(), &rows); err != nil {
		t.Fatal(err)
	}
	byID := make(map[string]summary, len(rows))
	for _, row := range rows {
		byID[row.ID] = row
	}
	for _, fixture := range fixtures {
		row := byID[fixture.id]
		if row.Tools == nil || *row.Tools != fixture.tools || row.Concurrency == nil || *row.Concurrency != fixture.concurrency {
			t.Errorf("%s: expected %d tools and concurrency %d, got %s", fixture.id, fixture.tools, fixture.concurrency, res.Body)
		}
	}
	draft := byID["dashboard-draft"]
	if !draft.HasTemp || draft.Tools != nil || draft.Concurrency != nil {
		t.Errorf("draft should have no applied configuration: %s", res.Body)
	}
}
