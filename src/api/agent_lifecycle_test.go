package api

import (
	"AgentSmith-HUB/agent"
	"AgentSmith-HUB/common"
	"AgentSmith-HUB/input"
	"AgentSmith-HUB/output"
	"AgentSmith-HUB/project"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/labstack/echo/v4"
)

func TestProjectAgentConcurrencyLifecycle(t *testing.T) {
	redisAddr := os.Getenv("HUB_TEST_REDIS_ADDR")
	if redisAddr == "" {
		t.Skip("set HUB_TEST_REDIS_ADDR to a disposable Redis instance")
	}
	if err := common.RedisInit(redisAddr, ""); err != nil {
		t.Fatal(err)
	}
	const agentID, inputID, outputID, projectID = "lifecycle_agent", "lifecycle_input", "lifecycle_output", "agent_lifecycle"
	const original = "system_prompt: old\ntimeout: 10s\nconcurrency: 2\n"
	const updated = "system_prompt: new\ntimeout: 10s\nconcurrency: 3\n"
	type modelCall struct {
		prompt  string
		release chan struct{}
	}
	calls := make(chan modelCall, 12)
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request struct{ Messages []agent.Message }
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil || len(request.Messages) < 2 {
			http.Error(w, "invalid test request", http.StatusBadRequest)
			return
		}
		call := modelCall{prompt: request.Messages[0].Content, release: make(chan struct{})}
		calls <- call
		select {
		case <-call.release:
			_, _ = io.WriteString(w, `{"choices":[{"message":{"role":"assistant","content":"{\"ok\":true}"}}]}`)
		case <-r.Context().Done():
		case <-t.Context().Done():
		}
	}))
	t.Cleanup(model.Close)
	previous := common.Config
	common.Config = &common.HubConfig{ConfigRoot: t.TempDir(), LLMApiKey: "test-key", LLMBaseURL: model.URL}
	t.Cleanup(func() { common.Config = previous })

	template, err := agent.NewAgent("", original, agentID)
	if err != nil {
		t.Fatal(err)
	}
	project.SetAgent(agentID, template)
	source := &input.Input{Id: inputID}
	project.SetInput(inputID, source)
	sink, err := output.NewOutput("", "type: print", outputID)
	if err != nil {
		t.Fatal(err)
	}
	project.SetOutput(outputID, sink)
	p, err := project.NewProject("", "content: |\n  INPUT."+inputID+" -> AGENT."+agentID+"\n  AGENT."+agentID+" -> OUTPUT."+outputID, projectID, false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		common.ProjectOperationMu.Lock()
		defer common.ProjectOperationMu.Unlock()
		if p.Status == common.StatusRunning {
			_ = p.Stop(false)
		}
		_ = common.SetProjectUserIntention(projectID, false)
		project.DeleteProject(projectID)
		project.DeleteInput(inputID)
		project.DeleteOutput(outputID)
		project.DeleteAgent(agentID)
		project.DeleteAgentNew(agentID)
		common.DeleteRawConfig("project", projectID)
	})

	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	results := make(chan map[string]interface{}, 12)
	start := func() *agent.Agent {
		t.Helper()
		// Keep the external source synthetic while starting the real Agent and Output.
		if err := source.StartForTesting(); err != nil {
			t.Fatal(err)
		}
		source.SetStatus(common.StatusRunning, nil)
		if err := p.Start(true); err != nil {
			t.Fatal(err)
		}
		a, ok := project.GetPNSAgent(p.FlowNodes[0].ToPNS)
		if !ok || a.Status != common.StatusRunning {
			t.Fatal("project did not start the Agent")
		}
		a.SetDownstream("test-tap", &results)
		return a
	}
	send := func(ids ...string) {
		t.Helper()
		for _, id := range ids {
			if !source.ProcessTestDataContext(ctx, map[string]interface{}{"id": id}) {
				t.Fatalf("source rejected %s", id)
			}
		}
	}
	awaitCalls := func(count int, prompt string) []modelCall {
		t.Helper()
		batch := make([]modelCall, 0, count)
		for range count {
			select {
			case call := <-calls:
				if prompt != "" && call.prompt != prompt {
					t.Fatalf("model prompt = %q, want %q", call.prompt, prompt)
				}
				batch = append(batch, call)
			case <-ctx.Done():
				t.Fatalf("only %d of %d requests started", len(batch), count)
			}
		}
		return batch
	}
	awaitResults := func(ids ...string) {
		t.Helper()
		wanted := make(map[string]bool, len(ids))
		for _, id := range ids {
			wanted[id] = true
		}
		for range ids {
			select {
			case msg := <-results:
				id, _ := msg["id"].(string)
				if !wanted[id] {
					t.Fatalf("unexpected or duplicate output: %v", msg)
				}
				delete(wanted, id)
			case <-ctx.Done():
				t.Fatalf("missing results: %v", wanted)
			}
		}
	}

	old := start()
	if err := common.SetProjectUserIntention(projectID, true); err != nil {
		t.Fatal(err)
	}
	send("old-a", "old-b", "queued")
	initial := awaitCalls(2, "old")
	if old.GetRunningTaskCount() != 2 || len(*old.UpStream[old.ProjectNodeSequence]) != 1 {
		t.Fatal("initial runtime did not hold two active events and one queued event")
	}

	e := echo.New()
	request := func(method string, handler echo.HandlerFunc, body any, expected int) {
		t.Helper()
		data, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest(method, "/", bytes.NewReader(data))
		req.Header.Set(echo.HeaderContentType, echo.MIMEApplicationJSON)
		res := httptest.NewRecorder()
		c := e.NewContext(req, res)
		c.SetParamNames("id")
		c.SetParamValues(agentID)
		if err := handler(c); err != nil || res.Code != expected {
			t.Fatalf("%s = %d, %s (%v)", method, res.Code, res.Body, err)
		}
	}
	change := map[string]string{"type": "agent", "id": agentID}
	request(http.MethodPut, updateAgent, map[string]string{"raw": "system_prompt: invalid\nconcurrency: 0"}, http.StatusOK)
	request(http.MethodPost, ApplySingleChange, change, http.StatusInternalServerError)
	request(http.MethodPut, updateAgent, map[string]string{"raw": updated}, http.StatusOK)
	request(http.MethodPost, ApplySingleChange, change, http.StatusOK)
	if raw, err := os.ReadFile(filepath.Join(common.Config.ConfigRoot, "agent", agentID+".yaml")); err != nil || string(raw) != updated {
		t.Fatalf("applied config was not persisted: %q (%v)", raw, err)
	}

	// While old calls are blocked, the asynchronous refresh holds the project lock.
	for common.ProjectOperationMu.TryLock() {
		common.ProjectOperationMu.Unlock()
		select {
		case <-ctx.Done():
			t.Fatal("runtime refresh did not start")
		case <-time.After(time.Millisecond):
		}
	}
	if live, _ := project.GetPNSAgent(old.ProjectNodeSequence); live != old {
		t.Fatal("replaced Agent before old calls finished")
	}
	for _, call := range initial {
		close(call.release)
	}
	awaitResults("old-a", "old-b")
	// The queued event can be picked up by the old worker just before it pauses.
	// It must still be forwarded exactly once as the runtime switches.
	close(awaitCalls(1, "")[0].release)
	awaitResults("queued")
	var live *agent.Agent
	for {
		live, _ = project.GetPNSAgent(old.ProjectNodeSequence)
		if live != nil && live != old {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal("updated runtime did not come online")
		case <-time.After(time.Millisecond):
		}
	}
	if live.Config.Concurrency != 3 || live.UpStream[old.ProjectNodeSequence] != old.UpStream[old.ProjectNodeSequence] {
		t.Fatal("published runtime did not retain its queue and adopt the updated concurrency")
	}
	send("new-a", "new-b", "new-c")
	active := awaitCalls(3, "new")
	if live.GetRunningTaskCount() != 3 {
		t.Fatal("updated runtime did not start three concurrent requests")
	}
	stopped := make(chan error, 1)
	go func() { stopped <- p.Stop(true) }()
	for source.DownstreamCount() != 0 {
		select {
		case <-ctx.Done():
			t.Fatal("project stop did not disconnect the source")
		case <-time.After(time.Millisecond):
		}
	}
	if live.GetRunningTaskCount() != 3 {
		t.Fatal("project did not wait for active events during stop")
	}
	for _, call := range active {
		close(call.release)
	}
	awaitResults("new-a", "new-b", "new-c")
	select {
	case err := <-stopped:
		if err != nil || p.Status != common.StatusStopped || live.GetRunningTaskCount() != 0 {
			t.Fatalf("project did not drain and stop: %v", err)
		}
	case <-ctx.Done():
		t.Fatal("project did not stop")
	}
	if source.DownstreamCount() != 0 {
		t.Fatal("stopped project still has an input route")
	}

	restarted := start()
	if restarted == live || restarted.Config.Concurrency != 3 {
		t.Fatal("restart did not load the updated concurrency")
	}
	send("restart-a", "restart-b", "restart-c")
	for _, call := range awaitCalls(3, "new") {
		close(call.release)
	}
	awaitResults("restart-a", "restart-b", "restart-c")
}
