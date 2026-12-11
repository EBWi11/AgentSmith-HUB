package api

import (
	"AgentSmith-HUB/common"
	"AgentSmith-HUB/project"
	"AgentSmith-HUB/rules_engine"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/labstack/echo/v4"
)

func TestComponentSamplesUsesExactSampler(t *testing.T) {
	addr := os.Getenv("HUB_TEST_REDIS_ADDR")
	if addr == "" {
		t.Skip("set HUB_TEST_REDIS_ADDR to a disposable Redis instance")
	}
	if err := common.RedisInit(addr, ""); err != nil {
		t.Fatal(err)
	}
	leader, node := common.IsCurrentNodeLeader(), common.GetNodeID()
	common.SetClusterState(true, "sample-test")
	t.Cleanup(func() { common.SetClusterState(leader, node) })

	manager := common.GetRedisSampleManager()
	if manager == nil {
		common.InitRedisSampleManager()
		manager = common.GetRedisSampleManager()
	}

	id := "Audit.Detect." + common.NewUUID()
	project.SetRuleset(id, &rules_engine.Ruleset{RulesetID: id})
	t.Cleanup(func() { project.DeleteRuleset(id) })
	own := "ruleset." + strings.ToLower(id)
	other := "output." + strings.ToLower(id)
	sequence := "input.source.ruleset." + strings.ToLower(id)
	for sampler, marker := range map[string]string{own: "ruleset payload", other: "unrelated payload"} {
		if err := manager.StoreSample(sampler, common.SampleData{
			Data: map[string]interface{}{"marker": marker}, Timestamp: time.Now(), ProjectNodeSequence: sequence,
		}); err != nil {
			t.Fatal(err)
		}
		for _, prefix := range []string{common.RedisSampleKeyPrefix, common.RedisSampleCountKey, common.RedisSampleHashKey} {
			t.Cleanup(func() { _ = common.RedisDel(prefix + sampler + ":" + sequence) })
		}
	}
	query := url.Values{"name": {"ruleset"}, "componentId": {id}}
	res := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/samplers/data?"+query.Encode(), nil)
	if err := GetSamplerData(echo.New().NewContext(req, res)); err != nil || res.Code != http.StatusOK {
		t.Fatalf("sample data status %d: %s (%v)", res.Code, res.Body, err)
	}
	var result map[string]map[string][]common.SampleData
	if err := json.Unmarshal(res.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	samples := result["ruleset"][sequence]
	if len(samples) != 1 {
		t.Fatalf("expected exactly one owned sample, got %+v", result)
	}
	data, ok := samples[0].Data.(map[string]interface{})
	if !ok || data["marker"] != "ruleset payload" {
		t.Fatalf("unexpected payload: %+v", samples[0])
	}
}
