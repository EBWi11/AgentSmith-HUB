package api

import (
	"AgentSmith-HUB/agent"
	"AgentSmith-HUB/cluster"
	"AgentSmith-HUB/common"
	"AgentSmith-HUB/local_plugin/add_rule"
	"AgentSmith-HUB/project"
	"AgentSmith-HUB/skill"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/labstack/echo/v4"
)

const writerRuleset = "rule_writer_fixture"

func setupWriter(t *testing.T) string {
	t.Helper()
	path := setupLocalRulesetTest(t, writerRuleset, "actual")
	leader, id := common.IsCurrentNodeLeader(), common.GetNodeID()
	common.SetNodeLeadership(true, "127.0.0.1")
	t.Cleanup(func() {
		common.SetNodeLeadership(leader, id)
		project.DeleteRulesetNew(writerRuleset)
		common.DeleteRawConfig("ruleset", writerRuleset)
	})
	return path
}

func ruleRequest(id string) add_rule.Request {
	return add_rule.Request{RulesetID: writerRuleset, RuleRaw: fmt.Sprintf(`<rule id="%s" name="review"><check type="EQU" field="event">%s</check></rule>`, id, id), AutoApply: true}
}

func writerFile(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func TestRuleWriteGuards(t *testing.T) {
	path := setupWriter(t)
	req := ruleRequest("one")
	req.Preview = true
	if res, err := writeRule(t.Context(), req); err != nil || res.Status != "preview" {
		t.Fatalf("preview: %+v %v", res, err)
	}
	req.Preview = false
	for _, raw := range []string{"<rule>", req.RuleRaw + "<extra/>", req.RuleRaw + "</root><root>", req.RuleRaw + req.RuleRaw, ruleRequest("r").RuleRaw, strings.Replace(req.RuleRaw, "EQU", "NOT_A_CHECK", 1)} {
		bad := req
		bad.RuleRaw = raw
		if _, err := writeRule(t.Context(), bad); err == nil {
			t.Errorf("accepted %s", raw)
		}
	}
	if _, err := os.Stat(path + ".new"); !os.IsNotExist(err) {
		t.Fatal("preview created a draft")
	}
	if writerFile(t, path) != localRulesetTestRaw {
		t.Fatal("formal changed")
	}
	if err := os.WriteFile(path, []byte("external edit"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := writeRule(t.Context(), req); err == nil || !strings.Contains(err.Error(), "changed on disk") {
		t.Fatal(err)
	}
	if writerFile(t, path) != "external edit" {
		t.Fatal("overwrote external edit")
	}
}

func TestRuleWriteDraftIsolation(t *testing.T) {
	path := setupWriter(t)
	req := ruleRequest("draft")
	req.AutoApply = false
	if res, err := writeRule(t.Context(), req); err != nil || res.Status != "pending" {
		t.Fatalf("stage: %+v %v", res, err)
	}
	draft := writerFile(t, path+".new")
	if !strings.Contains(draft, req.RuleRaw) {
		t.Fatal(draft)
	}
	for _, mode := range []string{"both", "file only", "memory only"} {
		if mode == "file only" {
			project.DeleteRulesetNew(writerRuleset)
		}
		if mode == "memory only" {
			project.SetRulesetNew(writerRuleset, draft)
			if err := os.Remove(path + ".new"); err != nil {
				t.Fatal(err)
			}
		}
		for _, auto := range []bool{true, false} {
			other := ruleRequest("other")
			other.AutoApply = auto
			if _, err := writeRule(t.Context(), other); err == nil || !strings.Contains(err.Error(), "pending changes") {
				t.Fatalf("%s %v", mode, err)
			}
		}
		if writerFile(t, path) != localRulesetTestRaw {
			t.Fatal("published prior draft")
		}
		if mode != "memory only" && writerFile(t, path+".new") != draft {
			t.Fatal("draft overwritten")
		}
	}
}

func TestAgentAndPluginTestsOnlyPreview(t *testing.T) {
	path := setupWriter(t)
	req := ruleRequest("sample")
	cfg := common.Config
	cfg.Token = "mock-management-token"
	var turns atomic.Int32
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		if strings.Contains(string(raw), cfg.Token) || strings.Contains(string(raw), ruleWriterToken) || r.Header.Get("token") != "" {
			t.Error("HUB credential reached provider")
		}
		if turns.Add(1) == 1 {
			args, _ := json.Marshal(map[string]any{"rulesetId": writerRuleset, "ruleContent": req.RuleRaw, "autoApply": true})
			fmt.Fprintf(w, `{"choices":[{"message":{"role":"assistant","tool_calls":[{"id":"1","type":"function","function":{"name":"tool_addRule","arguments":%q}}]}}]}`, args)
		} else {
			if !strings.Contains(string(raw), "preview") {
				t.Error("model did not see preview status")
			}
			fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","content":"{}"}}]}`)
		}
	}))
	defer model.Close()
	cfg.LLMApiKey = "fake"
	cfg.LLMBaseURL = model.URL
	e := echo.New()
	g := e.Group("", buildAuthMiddleware(""))
	g.POST("/test-agent-content", testAgent)
	g.POST("/test-plugin/:id", testPlugin)
	for url, payload := range map[string]any{
		"/test-agent-content":  map[string]any{"data": map[string]any{"k": "v"}, "content": "system_prompt: test\nmax_rounds: 2\ntools: [addRule]"},
		"/test-plugin/addRule": map[string]any{"data": map[string]any{"0": writerRuleset, "1": req.RuleRaw, "2": true}},
	} {
		body, _ := json.Marshal(payload)
		r := httptest.NewRequest("POST", url, strings.NewReader(string(body)))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("token", cfg.Token)
		w := httptest.NewRecorder()
		e.ServeHTTP(w, r)
		if w.Code != 200 || !strings.Contains(w.Body.String(), "preview") || strings.Contains(w.Body.String(), cfg.Token) {
			t.Fatal(w.Code, w.Body.String())
		}
	}
	if turns.Load() != 2 || writerFile(t, path) != localRulesetTestRaw {
		t.Fatal("test changed formal config")
	}
	if _, err := os.Stat(path + ".new"); !os.IsNotExist(err) {
		t.Fatal("test staged a rule")
	}
}

func TestRuleWriterCluster(t *testing.T) {
	addr := os.Getenv("HUB_TEST_REDIS_ADDR")
	if addr == "" {
		t.Skip("requires disposable Redis")
	}
	if err := common.RedisInit(addr, ""); err != nil {
		t.Fatal(err)
	}
	// A separate follower process has its own randomly generated writer token,
	// no management credential and a different local API port.
	if os.Getenv("HUB_RULE_WRITE_CHILD") == "1" {
		common.SetNodeLeadership(false, "127.0.0.2")
		common.Config = &common.HubConfig{APIPort: "1"}
		ctx := add_rule.WithCaller(t.Context(), add_rule.Caller{Agent: "writer", Project: "proj", RunID: "run-1"})
		out, ok, err := add_rule.EvalContext(ctx, writerRuleset, ruleRequest("forwarded").RuleRaw)
		if err != nil || !ok {
			t.Fatal(err)
		}
		var res add_rule.Result
		if json.Unmarshal([]byte(out.(string)), &res) != nil || res.Status != "applied" || res.Cluster != "published" {
			t.Fatalf("forward: %+v", res)
		}
		return
	}
	path := setupWriter(t)
	if err := os.Chmod(path, 0600); err != nil {
		t.Fatal(err)
	}
	original := cluster.GlobalInstructionManager
	cluster.InitInstructionManager()
	manager := cluster.GlobalInstructionManager
	defer func() {
		common.SetNodeLeadership(false, "127.0.0.2")
		manager.Stop()
		cluster.GlobalInstructionManager = original
	}()
	e := echo.New()
	e.POST(ruleWriterPath, receiveRule)
	endpoint := httptest.NewServer(e)
	defer endpoint.Close()
	_, common.Config.APIPort, _ = net.SplitHostPort(endpoint.Listener.Addr().String())
	if err := WriteLeaderNodeIDToRedis("127.0.0.1"); err != nil {
		t.Fatal(err)
	}
	common.Config.APIPort = "1"
	common.Config.Token = "management-test-only"
	w := httptest.NewRecorder()
	e.ServeHTTP(w, httptest.NewRequest("POST", ruleWriterPath, nil))
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("missing credential: %d", w.Code)
	}
	w = httptest.NewRecorder()
	wrong := httptest.NewRequest("POST", ruleWriterPath, nil)
	wrong.Header.Set("token", common.Config.Token)
	e.ServeHTTP(w, wrong)
	if w.Code != http.StatusUnauthorized {
		t.Fatal("expected dedicated writer credential")
	}
	req := ruleRequest("forwarded")
	child := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestRuleWriterCluster$")
	child.Env = append(os.Environ(), "HUB_RULE_WRITE_CHILD=1")
	if out, err := child.CombinedOutput(); err != nil {
		t.Fatalf("follower failed: %v %s", err, out)
	}
	if !strings.Contains(writerFile(t, path), req.RuleRaw) {
		t.Fatal("forwarded rule not saved")
	}
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0600 {
		t.Fatal("formal permissions changed after rule write")
	}
	audit, err := common.GetRedisClient().LIndex(t.Context(), "cluster:ops_history", 0).Result()
	if err != nil || !strings.Contains(audit, "run-1") || strings.Contains(audit, ruleWriterToken) {
		t.Fatal("audit missing attribution or contains credential")
	}
	before := writerFile(t, path)
	duplicate := req
	duplicate.RuleRaw = strings.Replace(req.RuleRaw, `id="forwarded"`, `id="other"`, 1)
	for _, same := range []add_rule.Request{req, duplicate} {
		if got, err := writeRule(t.Context(), same); err != nil || got.Status != "already_added" || got.RuleID != "forwarded" || writerFile(t, path) != before {
			t.Fatalf("duplicate: %+v %v", got, err)
		}
	}
	var wg sync.WaitGroup
	for i := range 4 {
		wg.Go(func() {
			_, err := writeRule(t.Context(), ruleRequest(fmt.Sprintf("parallel%d", i)))
			if err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	current := writerFile(t, path)
	if strings.Count(current, `id="parallel`) != 4 {
		t.Fatal("lost concurrent updates", current)
	}
	if s, _ := common.GetRawConfig("ruleset", writerRuleset); s != current {
		t.Fatal("getConfig cache stale")
	}
	cluster.GlobalInstructionManager = &cluster.InstructionManager{}
	if _, err := writeRule(t.Context(), ruleRequest("partial")); err == nil || !strings.Contains(err.Error(), "saved on leader") {
		t.Fatal("unreported publish failure", err)
	}
	if !strings.Contains(writerFile(t, path), "partial") {
		t.Fatal("local state not reported accurately")
	}
	common.SetNodeLeadership(false, "127.0.0.2")
	if _, _, err := add_rule.Eval(writerRuleset, req.RuleRaw); err == nil || !strings.Contains(err.Error(), "current leader") {
		t.Fatalf("demoted leader accepted request: %v", err)
	}
}

func TestCanceledRuleWrite(t *testing.T) {
	path := setupWriter(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := writeRule(ctx, ruleRequest("cancel")); err == nil {
		t.Fatal("write ignored cancellation")
	}
	if writerFile(t, path) != localRulesetTestRaw {
		t.Fatal("write after cancel")
	}
}

func TestRuleWriterProductionAgentStagesOnly(t *testing.T) {
	addr := os.Getenv("HUB_TEST_REDIS_ADDR")
	if addr == "" {
		t.Skip("requires disposable Redis")
	}
	if err := common.RedisInit(addr, ""); err != nil {
		t.Fatal(err)
	}
	path := setupWriter(t)
	req := ruleRequest("review")
	cfg := common.Config
	var turns atomic.Int32
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		if turns.Add(1) == 1 {
			args, _ := json.Marshal(map[string]any{"rulesetId": writerRuleset, "ruleContent": req.RuleRaw})
			fmt.Fprintf(w, `{"choices":[{"message":{"role":"assistant","tool_calls":[{"id":"1","type":"function","function":{"name":"tool_addRule","arguments":%q}}]}}]}`, args)
		} else {
			if !strings.Contains(string(raw), "pending") {
				t.Error("model did not see pending status")
			}
			fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","content":"{}"}}]}`)
		}
	}))
	defer model.Close()
	cfg.LLMApiKey = "fake"
	cfg.LLMBaseURL = model.URL
	a, err := agent.NewAgent("", "system_prompt: test\nmax_rounds: 2\ntools: [addRule]\nallow_auto_apply: false\nwritable_rulesets: ["+writerRuleset+"]", "writer")
	if err != nil {
		t.Fatal(err)
	}
	in := make(chan map[string]any, 1)
	out := make(chan map[string]any, 1)
	a.UpStream["in"] = &in
	a.SetDownstream("out", &out)
	if err := a.Start(); err != nil {
		t.Fatal(err)
	}
	defer a.Stop()
	in <- map[string]any{"event": "review"}
	select {
	case <-out:
	case <-time.After(4 * time.Second):
		t.Fatal("worker timed out")
	}
	if turns.Load() != 2 || writerFile(t, path) != localRulesetTestRaw || !strings.Contains(writerFile(t, path+".new"), req.RuleRaw) {
		t.Fatal("worker did not isolate draft")
	}
}

func TestRuleWriterRulesetAndProjectPreview(t *testing.T) {
	path := setupWriter(t)
	registerTestProjectEndpoints(t)
	router := componentTestRouter()
	raw := `<root type="DETECTION"><rule id="review" name="review">
 <check type="EQU" field="event">test</check>
 <append type="PLUGIN" field="outcome">addRule(target, content)</append>
 </rule></root>`
	data := map[string]any{"event": "test", "target": writerRuleset, "content": ruleRequest("sample").RuleRaw}
	project.SetRulesetNew(testRulesetID, raw)
	for url, content := range map[string]string{"/test-ruleset-content": raw, testProjectPath: componentTestFlow()} {
		resp := requestComponentTest(t, router, t.Context(), http.MethodPost, url, map[string]any{"content": content, "data": data}, 200)
		rows := resp.Results
		if url == testProjectPath {
			rows = resp.Outputs[testOutputID]
		}
		if !resp.Success || len(rows) != 1 || !strings.Contains(fmt.Sprint(rows[0]["outcome"]), "preview") {
			t.Fatalf("%s: %+v", url, resp)
		}
	}
	if writerFile(t, path) != localRulesetTestRaw {
		t.Fatal("test modified live rules")
	}
	if _, err := os.Stat(path + ".new"); !os.IsNotExist(err) {
		t.Fatal("test wrote a draft")
	}
}

func TestRulesetSkillWriteExample(t *testing.T) {
	setupWriter(t)
	s, err := skill.NewSkill("../../config/skill/hub_ruleset_expert.yaml", "", "hub_ruleset_expert")
	if err != nil {
		t.Fatal(err)
	}
	ref, err := s.Impl().Execute("get_reference", nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(ref, "\n") {
		if !strings.HasPrefix(strings.TrimSpace(line), `{"rulesetId"`) {
			continue
		}
		var args struct {
			RulesetID string `json:"rulesetId"`
			Content   string `json:"ruleContent"`
			Apply     *bool  `json:"autoApply"`
		}
		if err = json.Unmarshal([]byte(line), &args); err != nil || args.Apply == nil || *args.Apply || args.RulesetID != "cwpp_whitelist" {
			t.Fatalf("invalid skill example: %v", err)
		}
		result, err := writeRule(t.Context(), add_rule.Request{Caller: add_rule.Caller{Preview: true}, RulesetID: writerRuleset, RuleRaw: args.Content})
		if err != nil || result.Status != "preview" {
			t.Fatal(result, err)
		}
		return
	}
	t.Fatal("missing addRule example")
}

func TestRuleWriteReportsMergedLocation(t *testing.T) {
	path := setupWriter(t)
	req := ruleRequest("review")
	req.RuleRaw = `<rule id="review">
  <checklist><check type="PLUGIN">cidrMatch(ip)</check></checklist>
</rule>`
	for _, preview := range []bool{true, false} {
		req.Preview = preview
		req.AutoApply = false
		_, err := writeRule(t.Context(), req)
		if err == nil {
			t.Fatal("expected invalid arguments")
		}
		for _, part := range []string{"line ", "column ", `rule["review"] / checklist / check`, "cidrMatch", "cidr"} {
			if !strings.Contains(err.Error(), part) {
				t.Fatalf("missing %q: %v", part, err)
			}
		}
	}
	if _, err := os.Stat(path + ".new"); !os.IsNotExist(err) || writerFile(t, path) != localRulesetTestRaw {
		t.Fatal("validation modified configuration")
	}
}
