package api

import (
	"AgentSmith-HUB/common"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/labstack/echo/v4"
)

func TestLogsSearchRetainedHistoryAndReturnMetadata(t *testing.T) {
	addr := os.Getenv("HUB_TEST_REDIS_ADDR")
	if addr == "" {
		t.Skip("set HUB_TEST_REDIS_ADDR to a disposable Redis instance")
	}
	if err := common.RedisInit(addr, ""); err != nil {
		t.Fatal(err)
	}
	node := "archive-" + common.NewUUID()
	agentID := "log-review-" + common.NewUUID()
	for _, key := range []string{"cluster:error_logs:" + node, "cluster:agent_tool_logs:" + node,
		"hub:agent_logs:" + agentID, "hub:agent_log_comments:fixture-id"} {
		t.Cleanup(func() { _ = common.RedisDel(key) })
	}
	now := time.Now().UTC()
	old := now.Add(-2 * time.Hour)
	write := func(entry common.ErrorLogEntry) {
		t.Helper()
		entry.NodeID = node
		if err := common.WriteErrorLogToRedis(entry); err != nil {
			t.Fatal(err)
		}
	}
	write(common.ErrorLogEntry{
		Timestamp: old, Level: "ERROR", Source: "plugin", Message: "rule check failed",
		File: "engine_core.go", Line: 42, Function: "check", Details: map[string]interface{}{
			"plugin": "fixture", "rule_id": "traceable-rule",
		},
	})
	write(common.ErrorLogEntry{Timestamp: old, Level: "WARN", Source: "hub", Message: "queue elevated"})
	for range 510 {
		write(common.ErrorLogEntry{Timestamp: now, Level: "ERROR", Source: "hub", Message: "newer record"})
	}
	write(common.ErrorLogEntry{Timestamp: old, Level: "INFO", Source: "agent", Message: "tool started",
		Details: map[string]interface{}{"run_id": "fixture-id", "agent": agentID},
	})
	// Old tool events can still be found in the former shared stream.
	historical, _ := json.Marshal(common.ErrorLogEntry{Timestamp: old.Add(-time.Second), Level: "INFO", Source: "agent",
		Message: "historical tool event", NodeID: node, Details: map[string]interface{}{"run_id": "fixture-id"},
	})
	if err := common.RedisLPush("cluster:error_logs:"+node, historical, 10000); err != nil {
		t.Fatal(err)
	}

	duration := 3.25
	if err := common.WriteAgentLogToRedis(common.AgentLogEntry{
		ID: "fixture-id", Timestamp: old, AgentID: agentID, NodeID: node, DurationMS: &duration,
		ProjectID: "example", ProjectNodeSequence: "INPUT.events.AGENT.fixture",
		Trace: `[{"type":"tool","result":"retrieval marker"}]`, RawOutput: `{"event":"full output"}`,
		Error: "failed model call",
	}); err != nil {
		t.Fatal(err)
	}
	if err := common.WriteAgentLogToRedis(common.AgentLogEntry{
		ID: "different-id", Timestamp: now, AgentID: agentID, NodeID: node, RawInput: `{"event":"newer"}`,
	}); err != nil {
		t.Fatal(err)
	}
	if err := common.AppendAgentLogComment("fixture-id", common.AgentLogComment{Comment: "retained comment"}); err != nil {
		t.Fatal(err)
	}

	e := echo.New()
	e.GET("/error-logs", getErrorLogs)
	e.GET("/error-logs/nodes", getErrorLogNodes)
	e.GET("/agent-logs", getAgentLogs)
	read := func(path string, query url.Values, result any) {
		t.Helper()
		res := httptest.NewRecorder()
		e.ServeHTTP(res, httptest.NewRequest(http.MethodGet, path+"?"+query.Encode(), nil))
		if res.Code != http.StatusOK {
			t.Fatalf("%s returned %d: %s", path, res.Code, res.Body)
		}
		if err := json.Unmarshal(res.Body.Bytes(), result); err != nil {
			t.Fatal(err)
		}
	}

	var plugin ErrorLogResponse
	read("/error-logs", url.Values{
		"source": {"plugin"}, "plugin": {"fixture"}, "keyword": {"TRACEABLE-RULE"},
		"start_time": {old.Format(time.RFC3339Nano)},
	}, &plugin)
	if plugin.TotalCount != 1 || len(plugin.Logs) != 1 || plugin.Logs[0].File != "engine_core.go" ||
		plugin.Logs[0].Line != 42 || plugin.Logs[0].Function != "check" || plugin.Logs[0].Details["rule_id"] != "traceable-rule" {
		t.Fatalf("structured error missing from retained history: %+v", plugin)
	}

	var warnings ErrorLogResponse
	read("/error-logs", url.Values{
		"source": {"hub"}, "node_id": {node}, "level": {"warn"}, "keyword": {"queue"},
		"start_time": {old.Format(time.RFC3339Nano)},
	}, &warnings)
	if warnings.TotalCount != 1 || len(warnings.Logs) != 1 || warnings.Logs[0].Level != "WARN" {
		t.Fatalf("warning filter returned %+v", warnings)
	}

	var tools ErrorLogResponse
	read("/error-logs", url.Values{"source": {"agent"}, "run_id": {"fixture-id"}, "level": {"all"}, "node_id": {node}}, &tools)
	if tools.TotalCount != 2 || len(tools.Logs) != 2 || tools.Logs[0].Message != "tool started" {
		t.Fatalf("tool logs missing or out of order: %+v", tools)
	}

	var nodes struct{ Nodes []string }
	read("/error-logs/nodes", nil, &nodes)
	if !slices.Contains(nodes.Nodes, node) {
		t.Fatalf("historical node missing: %+v", nodes)
	}

	var runs AgentLogAPIResponse
	read("/agent-logs", url.Values{
		"agent": {agentID}, "project": {"INPUT.events"}, "keyword": {"RETRIEVAL MARKER"}, "status": {"failed"}, "limit": {"1"},
	}, &runs)
	if runs.TotalCount != 1 || runs.HasMore || len(runs.Logs) != 1 {
		t.Fatalf("agent run filters did not match before pagination: %+v", runs)
	}
	run := runs.Logs[0]
	if run.ID != "fixture-id" || run.DurationMS == nil || *run.DurationMS != duration ||
		run.RawOutput != `{"event":"full output"}` || len(run.Comments) != 1 || run.Comments[0].Comment != "retained comment" {
		t.Fatalf("incomplete agent run: %+v", run)
	}
}
