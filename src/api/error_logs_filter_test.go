package api

import (
	"AgentSmith-HUB/common"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"testing"
	"time"

	"github.com/labstack/echo/v4"
)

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
