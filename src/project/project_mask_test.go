package project

import (
	"context"
	"fmt"
	"testing"
	"time"
)

func TestProjectMaskLeavesRawBranchUnchanged(t *testing.T) {
	const graph = `content: |
  INPUT.logs -> OUTPUT.raw
  INPUT.logs -> RULESET.redact
  RULESET.redact -> OUTPUT.external
`
	configs := map[string]string{
		"input.logs": `type: kafka
kafka:
  brokers: ["localhost:9092"]
  group: mask-test
  topic: mask-test
`,
		"ruleset.redact": `<root type="EXCLUDE"><rule id="redact">
  <mask field="request.authorization"/>
  <mask field="message" pattern="(token=)[^&amp;\s]+">$1[REDACTED]</mask>
</rule></root>`,
		"output.raw":      "type: print",
		"output.external": "type: print",
	}
	p, err := NewProjectForTesting(graph, "mask-fanout", func(kind, id string) (string, error) {
		key := kind + "." + id
		raw, ok := configs[key]
		if !ok {
			return "", fmt.Errorf("no test configuration for %s", key)
		}
		return raw, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	results := map[string]chan map[string]interface{}{
		"raw":      make(chan map[string]interface{}, 2),
		"external": make(chan map[string]interface{}, 2),
	}
	if err := p.StartForTesting(func(p *Project) error {
		for _, out := range p.GetProjectOutputs() {
			out.SetTestCollector(func(msg map[string]interface{}) { results[out.Id] <- msg })
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := p.StopForTesting(time.Second); err != nil {
			t.Error(err)
		}
	})

	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	for _, in := range p.GetProjectInputs() {
		if !in.ProcessTestDataContext(ctx, map[string]interface{}{
			"request": map[string]interface{}{"authorization": "credential"},
			"message": "token=credential&action=read",
		}) {
			t.Fatal("project input did not accept the event")
		}
	}
	if !p.WaitForTestEvents(ctx) {
		t.Fatal("project did not finish processing")
	}
	for id, expected := range map[string]string{"raw": "credential", "external": "[REDACTED]"} {
		if len(results[id]) != 1 {
			t.Fatalf("output %s received %d events, want 1", id, len(results[id]))
		}
		got := <-results[id]
		if got["message"] != "token="+expected+"&action=read" || got["request"].(map[string]interface{})["authorization"] != expected {
			t.Fatalf("output %s received %#v", id, got)
		}
	}
}
