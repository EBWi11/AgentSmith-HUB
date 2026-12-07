package api

import (
	"AgentSmith-HUB/common"
	"AgentSmith-HUB/input"
	"AgentSmith-HUB/output"
	"AgentSmith-HUB/project"
	"AgentSmith-HUB/rules_engine"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/labstack/echo/v4"
)

const (
	testInputA       = "component_runtime_a"
	testInputB       = "component_runtime_b"
	testOutputID     = "component_runtime_output"
	testRulesetID    = "component_runtime_ruleset"
	testSavedProject = "component_runtime_project"
	testProjectPath  = "/test-project-content/input." + testInputA
	testInputConfig  = "type: kafka\nkafka:\n  brokers: [localhost:9092]\n  group: test\n  topic: test"
)

type componentTestResponse struct {
	Success bool                                `json:"success"`
	Error   string                              `json:"error"`
	IsTemp  bool                                `json:"isTemp"`
	Timeout bool                                `json:"timeout"`
	Warning string                              `json:"warning"`
	Inputs  []map[string]string                 `json:"inputs"`
	Outputs map[string][]map[string]interface{} `json:"outputs"`
	Results []map[string]interface{}            `json:"results"`
}

func componentTestRouter() *echo.Echo {
	e := echo.New()
	e.GET("/project-inputs/:id", getProjectInputs)
	e.POST("/project-inputs-content", getProjectInputs)
	e.POST("/test-project/:id", testProject)
	e.POST("/test-project-content/:inputNode", testProject)
	e.POST("/test-ruleset-content", testRuleset)
	e.POST("/test-ruleset/:id", testRuleset)
	return e
}

func requestComponentTest(t *testing.T, e *echo.Echo, ctx context.Context, method, path string, body any, status int) componentTestResponse {
	t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(method, path, bytes.NewReader(raw)).WithContext(ctx)
	req.Header.Set(echo.HeaderContentType, echo.MIMEApplicationJSON)
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, req)
	if rec.Code != status {
		t.Fatalf("%s %s: want HTTP %d, got %d: %s", method, path, status, rec.Code, rec.Body)
	}

	var response componentTestResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	return response
}

func registerTestProjectEndpoints(t *testing.T) {
	t.Helper()
	in, err := input.NewInput("", testInputConfig, testInputA)
	if err != nil {
		t.Fatal(err)
	}
	out, err := output.NewOutput("", "type: print", testOutputID)
	if err != nil {
		t.Fatal(err)
	}
	project.SetInput(testInputA, in)
	project.SetOutput(testOutputID, out)
	t.Cleanup(func() {
		project.DeleteInput(testInputA)
		project.DeleteOutput(testOutputID)
		project.DeleteRulesetNew(testRulesetID)
	})
}

func componentTestFlow() string {
	return fmt.Sprintf("content: |\n  INPUT.%s -> RULESET.%s\n  RULESET.%s -> OUTPUT.%s\n", testInputA, testRulesetID, testRulesetID, testOutputID)
}

func componentTestSequence(window, condition string) string {
	return fmt.Sprintf(`<root name="test" type="DETECTION">
  <rule id="sequence" name="sequence">
    <sequence within="%s" group_by="job" local_cache="false">
      <event id="a"><check type="EQU" field="step">start</check></event>
      <event id="b"><check type="EQU" field="step">finish</check></event>
      <condition>%s</condition>
    </sequence>
  </rule>
</root>`, window, condition)
}

func TestProjectTestUsesDraftTopologyAndComponentsWhileStopped(t *testing.T) {
	originalConfig := common.Config
	common.Config = &common.HubConfig{ConfigRoot: t.TempDir()}
	t.Cleanup(func() { common.Config = originalConfig })

	registerTestProjectEndpoints(t)
	oldGraph := fmt.Sprintf("content: |\n  INPUT.%s -> OUTPUT.%s\n", testInputA, testOutputID)
	stopped, err := project.NewProject("", oldGraph, testSavedProject, true)
	if err != nil {
		t.Fatal(err)
	}
	stopped.Testing = false
	project.SetProject(testSavedProject, stopped)
	t.Cleanup(func() { project.DeleteProject(testSavedProject) })

	e := componentTestRouter()
	ctx := context.Background()
	inputsPath := "/project-inputs/" + testSavedProject
	runPath := "/test-project/" + testSavedProject
	data := map[string]any{"step": "draft"}

	requireInput := func(resp componentTestResponse, id string) {
		t.Helper()
		if !resp.Success || len(resp.Inputs) != 1 || resp.Inputs[0]["id"] != "input."+id {
			t.Fatalf("expected input %s: %+v", id, resp)
		}
	}
	requireInput(requestComponentTest(t, e, ctx, http.MethodGet, inputsPath, nil, 200), testInputA)
	resp := requestComponentTest(t, e, ctx, http.MethodPost, runPath, map[string]any{"input_node": "input." + testInputA, "data": data}, 200)
	if !resp.Success || len(resp.Outputs[testOutputID]) != 1 || resp.IsTemp {
		t.Fatalf("unexpected stopped project test: %+v", resp)
	}

	rule := func(step string) string {
		return fmt.Sprintf(`<root name="test" type="DETECTION"><rule id="match" name="match"><check type="EQU" field="step">%s</check></rule></root>`, step)
	}
	formal, err := rules_engine.NewRuleset("", rule("formal"), testRulesetID)
	if err != nil {
		t.Fatal(err)
	}
	project.SetRuleset(testRulesetID, formal)
	t.Cleanup(func() { project.DeleteRuleset(testRulesetID) })
	ruleFile, _ := GetComponentPath("ruleset", testRulesetID, true)
	if err := os.WriteFile(ruleFile, []byte(rule("draft")), 0600); err != nil {
		t.Fatal(err)
	}

	// This input and project graph exist only as drafts.
	project.SetInputNew(testInputB, testInputConfig)
	t.Cleanup(func() { project.DeleteInputNew(testInputB) })
	newGraph := strings.ReplaceAll(componentTestFlow(), testInputA, testInputB)
	projectFile, _ := GetComponentPath("project", testSavedProject, true)
	if err := os.WriteFile(projectFile, []byte(newGraph), 0600); err != nil {
		t.Fatal(err)
	}
	requireInput(requestComponentTest(t, e, ctx, http.MethodGet, inputsPath, nil, 200), testInputB)
	requireInput(requestComponentTest(t, e, ctx, http.MethodPost, "/project-inputs-content", map[string]any{"content": newGraph}, 200), testInputB)
	requestComponentTest(t, e, ctx, http.MethodGet, "/project-inputs/unsaved", nil, 404)
	requestComponentTest(t, e, ctx, http.MethodPost, "/project-inputs-content", map[string]any{"content": "content: invalid"}, 400)

	for _, response := range []componentTestResponse{
		requestComponentTest(t, e, ctx, http.MethodPost, runPath, map[string]any{"input_node": "input." + testInputB, "data": data}, 200),
		requestComponentTest(t, e, ctx, http.MethodPost, "/test-project-content/input."+testInputB, map[string]any{"content": newGraph, "data": data}, 200),
	} {
		if !response.Success || response.Timeout || !response.IsTemp || len(response.Outputs[testOutputID]) != 1 {
			t.Fatalf("expected one result from the draft graph and ruleset: %+v", response)
		}
	}

	rulesetResult := requestComponentTest(t, e, ctx, http.MethodPost, "/test-ruleset/"+testRulesetID, map[string]any{"data": data}, 200)
	if !rulesetResult.Success || !rulesetResult.IsTemp || len(rulesetResult.Results) != 1 {
		t.Fatalf("expected standalone test to use the same draft: %+v", rulesetResult)
	}
	if stopped.Status != common.StatusStopped || formal.RawConfig != rule("formal") || formal.Status != common.StatusStopped {
		t.Fatal("testing changed a registered component")
	}
}

func TestProjectTestBatchAndOutputCollection(t *testing.T) {
	registerTestProjectEndpoints(t)
	e := componentTestRouter()
	ctx := context.Background()
	flow := componentTestFlow()
	start := map[string]any{"job": "one", "step": "start"}
	finish := map[string]any{"job": "one", "step": "finish"}
	run := func(field string, data any, want int) {
		t.Helper()
		resp := requestComponentTest(t, e, ctx, http.MethodPost, testProjectPath, map[string]any{"content": flow, field: data}, 200)
		if !resp.Success || resp.Timeout || len(resp.Outputs[testOutputID]) != want {
			t.Fatalf("want %d output events, got %d: %s", want, len(resp.Outputs[testOutputID]), resp.Warning)
		}
	}

	project.SetRulesetNew(testRulesetID, componentTestSequence("30s", "a -> b"))
	run("data", start, 0)
	run("data", finish, 0)
	run("data", []any{start, finish}, 1)
	run("datas", []any{start, finish}, 1)
	run("data", []any{finish, start}, 0)

	for _, invalid := range []any{[]any{}, []any{start, "invalid"}} {
		resp := requestComponentTest(t, e, ctx, http.MethodPost, testProjectPath, map[string]any{"content": flow, "data": invalid}, 400)
		if resp.Error == "" {
			t.Fatal("expected an input validation error")
		}
	}

	// Redis-configured frequency and distinct counting use request-local state.
	project.SetRulesetNew(testRulesetID, `<root name="test" type="DETECTION">
  <rule id="frequency" name="frequency"><threshold group_by="job" range="30s" local_cache="false">1</threshold></rule>
  <rule id="distinct" name="distinct"><threshold group_by="job" range="30s" count_type="CLASSIFY" count_field="step" local_cache="false">1</threshold></rule>
</root>`)
	run("data", []any{start, start}, 1)
	run("data", []any{start, finish}, 2)
	run("data", finish, 0)

	const matches = 250
	var xml strings.Builder
	xml.WriteString(`<root name="test" type="DETECTION">`)
	for i := range matches {
		fmt.Fprintf(&xml, `<rule id="hit%d" name="hit"><check type="EQU" field="step">start</check></rule>`, i)
	}
	xml.WriteString("</root>")
	project.SetRulesetNew(testRulesetID, xml.String())
	run("data", start, matches)
}

func TestComponentTestsWaitForTrailingAbsenceAndReportTimeout(t *testing.T) {
	registerTestProjectEndpoints(t)
	e := componentTestRouter()
	ctx := context.Background()
	start := map[string]any{"job": "one", "step": "start"}
	finish := map[string]any{"job": "one", "step": "finish"}
	const window = "6s"
	absenceRule := componentTestSequence(window, "a -> !b")
	project.SetRulesetNew(testRulesetID, absenceRule)

	for _, mode := range []struct {
		name    string
		path    string
		content string
	}{
		{"ruleset", "/test-ruleset-content", absenceRule},
		{"project", testProjectPath, componentTestFlow()},
	} {
		t.Run(mode.name, func(t *testing.T) {
			t.Parallel()
			run := func(ctx context.Context, data any) (componentTestResponse, int) {
				t.Helper()
				resp := requestComponentTest(t, e, ctx, http.MethodPost, mode.path, map[string]any{"content": mode.content, "data": data}, 200)
				return resp, len(resp.Results) + len(resp.Outputs[testOutputID])
			}

			timeoutCtx, cancel := context.WithTimeout(ctx, 150*time.Millisecond)
			resp, count := run(timeoutCtx, start)
			cancel()
			if !resp.Success || !resp.Timeout || resp.Warning == "" || count != 0 {
				t.Fatalf("expected timeout and an incomplete-results warning: %+v", resp)
			}

			resp, count = run(ctx, []any{start, finish})
			if !resp.Success || resp.Timeout || count != 0 {
				t.Fatalf("expected the second event to cancel the absence alert: %+v", resp)
			}

			resp, count = run(ctx, start)
			if !resp.Success || resp.Timeout || count != 1 {
				t.Fatalf("expected an alert after the absence window: %+v", resp)
			}
		})
	}
}
