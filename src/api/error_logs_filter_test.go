package api

import (
	"AgentSmith-HUB/common"
	"AgentSmith-HUB/project"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"reflect"
	"testing"
	"time"

	"github.com/labstack/echo/v4"
)

func TestErrorLogSummaryMatchesDashboardLinks(t *testing.T) {
	redisAddr := os.Getenv("HUB_TEST_REDIS_ADDR")
	if redisAddr == "" {
		t.Skip("set HUB_TEST_REDIS_ADDR to a disposable Redis instance")
	}
	if err := common.RedisInit(redisAddr, ""); err != nil {
		t.Fatal(err)
	}
	const (
		first       = "summary.web"
		second      = "summary.web-archive"
		sharedInput = "INPUT.summary.web"
		ruleset     = "INPUT.summary.web.RULESET.summary.detection"
	)
	for _, id := range []string{first, second} {
		nodes := []project.FlowNode{{FromPNS: sharedInput, ToPNS: "OUTPUT." + id}}
		if id == first {
			nodes = append(nodes, project.FlowNode{FromPNS: sharedInput, ToPNS: ruleset},
				project.FlowNode{FromPNS: ruleset, ToPNS: "OUTPUT." + id})
		}
		project.SetProject(id, &project.Project{Id: id, Status: common.StatusStopped, BackUpFlowNodes: nodes})
		t.Cleanup(func() { project.DeleteProject(id) })
	}
	nodeA, nodeB := "summary-a-"+common.NewUUID(), "summary-b-"+common.NewUUID()
	for _, node := range []string{nodeA, nodeB} {
		t.Cleanup(func() { _ = common.RedisDelMultiple("cluster:error_logs:"+node, "cluster:agent_tool_logs:"+node) })
	}
	// Use an isolated day to avoid unrelated history in test Redis and exercise calendar boundaries.
	day := time.Date(2026, time.December, 8, 0, 0, 0, 0, time.Local)
	for _, entry := range []common.ErrorLogEntry{
		{NodeID: nodeA, Timestamp: day, Source: "hub", Level: "ERROR", Message: "shared input", Details: map[string]any{"project_node_sequence": sharedInput}},
		{NodeID: nodeA, Timestamp: day, Source: "plugin", Level: "ERROR", Message: "ruleset plugin", Details: map[string]any{"project_node_sequence": ruleset}},
		{NodeID: nodeB, Timestamp: day, Source: "agent", Level: "ERROR", Message: "legacy agent tool", Details: map[string]any{"project": first}},
		{NodeID: nodeB, Timestamp: day.AddDate(0, 0, 1).Add(-time.Nanosecond), Source: "hub", Level: "FATAL", Message: "explicit project", Details: map[string]any{"project_id": second, "project_node_sequence": ruleset}},
		{NodeID: nodeB, Timestamp: day, Source: "hub", Level: "ERROR", Message: "remote destination", Details: map[string]any{"project": first, "logstore": "remote"}},
		{NodeID: nodeA, Timestamp: day, Source: "agent", Level: "INFO", Message: "agent success", Details: map[string]any{"project": first}},
		{NodeID: nodeA, Timestamp: day, Source: "hub", Level: "WARN", Message: "warning", Details: map[string]any{"project": first}},
		{NodeID: nodeA, Timestamp: day.Add(-time.Nanosecond), Source: "hub", Level: "ERROR", Message: "previous day", Details: map[string]any{"project": first}},
		{NodeID: nodeB, Timestamp: day.AddDate(0, 0, 1), Source: "agent", Level: "ERROR", Message: "next day", Details: map[string]any{"project": first}},
	} {
		if err := common.WriteErrorLogToRedis(entry); err != nil {
			t.Fatal(err)
		}
	}
	e := echo.New()
	e.GET("/error-logs", getErrorLogs)
	e.GET("/error-logs/summary", getErrorLogSummary)
	date := day.Format(time.DateOnly)
	read := func(path string, params url.Values, result any) {
		t.Helper()
		params.Set("date", date)
		rec := httptest.NewRecorder()
		e.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path+"?"+params.Encode(), nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("HTTP %d: %s", rec.Code, rec.Body)
		}
		if err := json.Unmarshal(rec.Body.Bytes(), result); err != nil {
			t.Fatal(err)
		}
	}
	var summary struct {
		Date string `json:"date"`
		common.ErrorLogSummary
	}
	read("/error-logs/summary", url.Values{}, &summary)
	if summary.Date != date || summary.OtherFailures != 4 ||
		!reflect.DeepEqual(summary.ProjectFailures, map[string]int{first: 3, second: 2}) {
		t.Fatalf("unexpected summary: %+v", summary)
	}

	for _, selection := range []struct {
		query url.Values
		want  int
	}{
		{url.Values{"source": {"other"}}, summary.OtherFailures},
		{url.Values{"project": {first}}, summary.ProjectFailures[first]},
		{url.Values{"project": {second}}, summary.ProjectFailures[second]},
		{url.Values{"project": {first + "-missing"}}, 0},
		{url.Values{"project": {first}, "source": {"plugin"}}, 1},
		{url.Values{"project": {first}, "source": {"other"}}, 2},
	} {
		selection.query.Set("limit", "1")
		var result ErrorLogResponse
		read("/error-logs", selection.query, &result)
		if result.TotalCount != selection.want || len(result.Logs) != min(1, selection.want) ||
			result.HasMore != (selection.want > 1) {
			t.Fatalf("%v wanted %d results, got %+v", selection.query, selection.want, result)
		}
	}
}

func TestErrorLogsFilterByPluginAndDate(t *testing.T) {
	redisAddr := os.Getenv("HUB_TEST_REDIS_ADDR")
	if redisAddr == "" {
		t.Skip("set HUB_TEST_REDIS_ADDR to a disposable Redis instance")
	}
	if err := common.RedisInit(redisAddr, ""); err != nil {
		t.Fatal(err)
	}
	node := "plugin-filter-" + common.NewUUID()
	t.Cleanup(func() { _ = common.RedisDel("cluster:error_logs:" + node) })
	day := time.Date(2026, time.December, 10, 0, 0, 0, 0, time.Local)
	fixtures := []struct {
		message   string
		source    string
		level     string
		attr      string
		plugin    string
		timestamp time.Time
	}{
		{"first", "plugin", "ERROR", "plugin", "geoIP", day},
		{"last", "plugin", "FATAL", "name", "geoIP", day.AddDate(0, 0, 1).Add(-time.Nanosecond)},
		{"wrong plugin", "plugin", "ERROR", "plugin", "geoIP_extra", day},
		{"wrong source", "hub", "ERROR", "plugin", "geoIP", day},
		{"wrong level", "plugin", "WARN", "plugin", "geoIP", day},
		{"previous day", "plugin", "ERROR", "plugin", "geoIP", day.Add(-time.Nanosecond)},
		{"next day", "plugin", "ERROR", "plugin", "geoIP", day.AddDate(0, 0, 1)},
	}
	for _, fixture := range fixtures {
		if err := common.WriteErrorLogToRedis(common.ErrorLogEntry{
			NodeID:    node,
			Message:   fixture.message,
			Source:    fixture.source,
			Level:     fixture.level,
			Timestamp: fixture.timestamp,
			Details:   map[string]interface{}{fixture.attr: fixture.plugin},
		}); err != nil {
			t.Fatal(err)
		}
	}

	query := url.Values{
		"node_id": {node},
		"plugin":  {"geoIP"},
		"date":    {day.Format("2006-01-02")},
		"limit":   {"1"},
	}
	e := echo.New()
	for _, page := range []struct {
		offset  string
		message string
		hasMore bool
	}{
		{"0", "last", true},
		{"1", "first", false},
		{"2", "", false},
	} {
		query.Set("offset", page.offset)
		req := httptest.NewRequest(http.MethodGet, "/error-logs?"+query.Encode(), nil)
		rec := httptest.NewRecorder()
		if err := getErrorLogs(e.NewContext(req, rec)); err != nil {
			t.Fatal(err)
		}
		if rec.Code != http.StatusOK {
			t.Fatalf("status %d: %s", rec.Code, rec.Body)
		}
		var result ErrorLogResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		var message string
		if len(result.Logs) == 1 {
			message = result.Logs[0].Message
		}
		if result.TotalCount != 2 || result.HasMore != page.hasMore || len(result.Logs) > 1 || message != page.message {
			t.Fatalf("offset %s: %+v", page.offset, result)
		}
	}
}
