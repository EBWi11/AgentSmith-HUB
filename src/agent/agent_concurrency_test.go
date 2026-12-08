package agent

import (
	"AgentSmith-HUB/common"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestAgentConcurrencyRejectsInvalidValues(t *testing.T) {
	for _, value := range []string{"0", "-1", "1.5", `"2"`} {
		err := Verify("", "system_prompt: Analyze events\nconcurrency: "+value)
		if err == nil || !strings.Contains(err.Error(), "concurrency must be a positive integer") {
			t.Errorf("concurrency %s: expected validation error, got %v", value, err)
		}
	}
}

func TestAgentProcessesUpToConfiguredConcurrency(t *testing.T) {
	for _, tc := range []struct {
		name          string
		config        string
		workers       int
		stopWhileBusy bool
	}{
		{name: "default is serial", workers: 1},
		{name: "two workers", config: "concurrency: 2\n", workers: 2},
		{name: "stop cancels both workers", config: "concurrency: 2\n", workers: 2, stopWhileBusy: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const batchSize = 3
			started := make(chan struct{}, batchSize)
			release := make(chan struct{})
			model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if _, err := io.Copy(io.Discard, r.Body); err != nil {
					return
				}
				started <- struct{}{}
				select {
				case <-release:
					_, _ = io.WriteString(w, `{"choices":[{"message":{"role":"assistant","content":"{\"ok\":true}"}}]}`)
				case <-r.Context().Done():
				case <-t.Context().Done():
				}
			}))
			t.Cleanup(model.Close)
			previous := common.Config
			common.Config = &common.HubConfig{LLMApiKey: "test-key", LLMBaseURL: model.URL}
			t.Cleanup(func() { common.Config = previous })

			a, err := NewAgent("", "system_prompt: Analyze events\ntimeout: 10s\n"+tc.config, "concurrency-test")
			if err != nil {
				t.Fatal(err)
			}
			in := make(chan map[string]interface{}, batchSize)
			out := make(chan map[string]interface{}, batchSize)
			a.UpStream["input"] = &in
			a.SetDownstream("output", &out)
			for id := range batchSize {
				in <- map[string]interface{}{"id": id}
			}
			if err := a.StartForTesting(); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if err := a.Stop(); err != nil {
					t.Error(err)
				}
			})

			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			for range tc.workers {
				select {
				case <-started:
				case <-ctx.Done():
					t.Fatal("configured workers did not reach the model concurrently")
				}
			}
			select {
			case <-started:
				t.Fatal("another model request started before a worker was released")
			case <-time.After(30 * time.Millisecond):
			}
			if got := a.GetRunningTaskCount(); got != int64(tc.workers) {
				t.Fatalf("running tasks = %d, want %d", got, tc.workers)
			}
			if tc.stopWhileBusy {
				if err := a.StopWithTimeout(time.Second); err != nil {
					t.Fatal(err)
				}
				if got := a.GetRunningTaskCount(); got != 0 {
					t.Fatalf("running tasks after stop = %d, want 0", got)
				}
				return
			}

			close(release)
			seen := make(map[int]bool, batchSize)
			for index := range batchSize {
				select {
				case result := <-out:
					id, ok := result["id"].(int)
					if !ok || id < 0 || id >= batchSize || seen[id] {
						t.Fatalf("unexpected or duplicate output: %v", result)
					}
					if tc.workers == 1 && id != index {
						t.Fatalf("serial output %d has event %d", index, id)
					}
					seen[id] = true
				case <-ctx.Done():
					t.Fatal("not all events reached the output")
				}
			}
		})
	}
}
