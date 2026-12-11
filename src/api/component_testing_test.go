package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/labstack/echo/v4"
)

func TestRulesetTestRejectsNonObjectArrayItems(t *testing.T) {
	body, err := json.Marshal(map[string]interface{}{
		"content": `<root name="test" type="DETECTION"></root>`,
		"data": []interface{}{
			map[string]interface{}{"event_type": "login"},
			"not-an-object",
		},
	})
	if err != nil {
		t.Fatalf("marshal request: %v", err)
	}

	e := echo.New()
	req := httptest.NewRequest(http.MethodPost, "/test-ruleset-content", bytes.NewReader(body))
	req.Header.Set(echo.HeaderContentType, echo.MIMEApplicationJSON)
	rec := httptest.NewRecorder()
	c := e.NewContext(req, rec)

	if err := testRuleset(c); err != nil {
		t.Fatalf("testRuleset returned error: %v", err)
	}
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected status 400, got %d body=%s", rec.Code, rec.Body.String())
	}

	var resp struct {
		Success bool   `json:"success"`
		Error   string `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response: %v body=%s", err, rec.Body.String())
	}
	if resp.Success {
		t.Fatalf("expected failure response, got body=%s", rec.Body.String())
	}
	if !strings.Contains(resp.Error, "data[1] must be an object") {
		t.Fatalf("expected data item error, got %#v", resp)
	}
}

func TestRulesetTestCEPEventTimeBatches(t *testing.T) {
	content, err := os.ReadFile("../rules_engine/testdata/rulesets/cep_event_time_window.xml")
	if err != nil {
		t.Fatal(err)
	}
	fixture, err := os.ReadFile("../rules_engine/testdata/events/cep_event_time_batches.json")
	if err != nil {
		t.Fatal(err)
	}
	var batches []struct {
		Name           string           `json:"name"`
		Data           []map[string]any `json:"data"`
		Hits           int              `json:"hits"`
		StartTimestamp string           `json:"start_timestamp"`
	}
	if err := json.Unmarshal(fixture, &batches); err != nil {
		t.Fatal(err)
	}
	if len(batches) == 0 || len(batches[0].Data) < 2 || batches[0].Hits != 1 {
		t.Fatal("expected the first batch to contain a complete sequence")
	}

	type match struct {
		SequenceEvents map[string]map[string]any `json:"_sequence_events"`
	}
	e := echo.New()
	run := func(t *testing.T, field string, events any, wantHits int) []match {
		t.Helper()
		body, err := json.Marshal(map[string]any{"content": string(content), field: events})
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest(http.MethodPost, "/test-ruleset-content", bytes.NewReader(body))
		req.Header.Set(echo.HeaderContentType, echo.MIMEApplicationJSON)
		rec := httptest.NewRecorder()
		if err := testRuleset(e.NewContext(req, rec)); err != nil {
			t.Fatal(err)
		}
		var response struct {
			Success bool    `json:"success"`
			Timeout bool    `json:"timeout"`
			Results []match `json:"results"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
			t.Fatal(err)
		}
		if rec.Code != http.StatusOK || !response.Success || response.Timeout || len(response.Results) != wantHits {
			t.Fatalf("expected %d hits, got HTTP %d with %s", wantHits, rec.Code, rec.Body.String())
		}
		return response.Results
	}

	for _, batch := range batches {
		t.Run(batch.Name, func(t *testing.T) {
			results := run(t, "data", batch.Data, batch.Hits)
			if batch.StartTimestamp != "" && results[0].SequenceEvents["start"]["timestamp"] != batch.StartTimestamp {
				t.Fatalf("expected start event at %s, got %+v", batch.StartTimestamp, results[0].SequenceEvents["start"])
			}
		})
	}
	t.Run("datas_and_request_isolation", func(t *testing.T) {
		for _, event := range batches[0].Data {
			run(t, "data", event, 0)
		}
		run(t, "datas", batches[0].Data, batches[0].Hits)
	})
}

func TestOutputContentTestUsesProvidedConfig(t *testing.T) {
	body, err := json.Marshal(map[string]interface{}{
		"content": "type: print",
		"data": map[string]interface{}{
			"message": "hello output content test",
		},
	})
	if err != nil {
		t.Fatalf("marshal request: %v", err)
	}

	e := echo.New()
	req := httptest.NewRequest(http.MethodPost, "/test-output-content", bytes.NewReader(body))
	req.Header.Set(echo.HeaderContentType, echo.MIMEApplicationJSON)
	rec := httptest.NewRecorder()
	c := e.NewContext(req, rec)

	if err := testOutput(c); err != nil {
		t.Fatalf("testOutput returned error: %v", err)
	}
	if rec.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d body=%s", rec.Code, rec.Body.String())
	}

	var resp struct {
		Success    bool                   `json:"success"`
		IsTemp     bool                   `json:"isTemp"`
		OutputType string                 `json:"outputType"`
		Metrics    map[string]interface{} `json:"metrics"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response: %v body=%s", err, rec.Body.String())
	}
	if !resp.Success {
		t.Fatalf("expected success response, got body=%s", rec.Body.String())
	}
	if !resp.IsTemp {
		t.Fatalf("expected content-mode output test to be marked temporary, got %#v", resp)
	}
	if resp.OutputType != "print" {
		t.Fatalf("expected print output type, got %q", resp.OutputType)
	}
	if got, ok := resp.Metrics["produceTotal"].(float64); !ok || got != 1 {
		t.Fatalf("expected produceTotal 1, got %#v", resp.Metrics)
	}
}

func TestInputConnectCheckWithConfigReturnsStructuredConfigError(t *testing.T) {
	body, err := json.Marshal(map[string]interface{}{
		"raw": "type: unsupported_input_type",
	})
	if err != nil {
		t.Fatalf("marshal request: %v", err)
	}

	e := echo.New()
	req := httptest.NewRequest(http.MethodPost, "/connect-check/input/test-input", bytes.NewReader(body))
	req.Header.Set(echo.HeaderContentType, echo.MIMEApplicationJSON)
	rec := httptest.NewRecorder()
	c := e.NewContext(req, rec)
	c.SetParamNames("type", "id")
	c.SetParamValues("input", "test-input")

	if err := connectCheck(c); err != nil {
		t.Fatalf("connectCheck returned error: %v", err)
	}
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected status 400, got %d body=%s", rec.Code, rec.Body.String())
	}

	var resp struct {
		Status  string `json:"status"`
		Message string `json:"message"`
		Details struct {
			ConnectionStatus string                   `json:"connection_status"`
			ConnectionErrors []map[string]interface{} `json:"connection_errors"`
		} `json:"details"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response: %v body=%s", err, rec.Body.String())
	}
	if resp.Status != "error" {
		t.Fatalf("expected error status, got %#v", resp)
	}
	if resp.Details.ConnectionStatus != "configuration_error" {
		t.Fatalf("expected configuration_error, got %#v", resp)
	}
	if len(resp.Details.ConnectionErrors) == 0 {
		t.Fatalf("expected connection_errors detail, got %#v", resp)
	}
	if !strings.Contains(resp.Message, "Failed to create temporary input") {
		t.Fatalf("expected temporary input error message, got %#v", resp)
	}
}

// A single-output test must not reach the destination. Before the test runtime
// was used here, this exact config (an unreachable broker) went through Start(),
// which built a real producer and delivered the payload; a reachable broker would
// have received it. Testing must stay side-effect free, like the project test.
func TestOutputContentTestDoesNotContactDestination(t *testing.T) {
	body, err := json.Marshal(map[string]interface{}{
		"content": `type: kafka
kafka:
  brokers: ["127.0.0.1:1"]
  topic: "agentsmith-test-must-not-deliver"
`,
		"data": map[string]interface{}{
			"message": "should never leave the process",
		},
	})
	if err != nil {
		t.Fatalf("marshal request: %v", err)
	}

	e := echo.New()
	req := httptest.NewRequest(http.MethodPost, "/test-output-content", bytes.NewReader(body))
	req.Header.Set(echo.HeaderContentType, echo.MIMEApplicationJSON)
	rec := httptest.NewRecorder()
	c := e.NewContext(req, rec)

	if err := testOutput(c); err != nil {
		t.Fatalf("testOutput returned error: %v", err)
	}
	if rec.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d body=%s", rec.Code, rec.Body.String())
	}

	var resp struct {
		Success bool                   `json:"success"`
		DryRun  bool                   `json:"dryRun"`
		Metrics map[string]interface{} `json:"metrics"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response: %v body=%s", err, rec.Body.String())
	}
	if !resp.Success {
		t.Fatalf("expected success without contacting the broker, got body=%s", rec.Body.String())
	}
	if !resp.DryRun {
		t.Fatalf("expected the response to be marked as a dry run, got body=%s", rec.Body.String())
	}
	if got, ok := resp.Metrics["produceTotal"].(float64); !ok || got != 1 {
		t.Fatalf("expected produceTotal 1, got %#v", resp.Metrics)
	}
}
