package agent

import (
	"sync"
	"testing"
)

func TestAgentBranchesOwnTheirEvents(t *testing.T) {
	// Using zero model rounds keeps this exercise local while reaching the same
	// event-annotation code used for a model error.
	event := map[string]interface{}{"llm": map[string]interface{}{"upstream": "kept"}}
	results := make([]map[string]interface{}, 2)
	var workers sync.WaitGroup
	for i, id := range []string{"left", "right"} {
		a := &Agent{Id: id, Config: &AgentConfig{Timeout: "1s"}}
		workers.Go(func() { results[i], _ = a.ProcessMessageWithTrace(event) })
	}
	workers.Wait()

	if len(event["llm"].(map[string]interface{})) != 1 {
		t.Fatalf("source event changed: %#v", event)
	}
	for i, id := range []string{"left", "right"} {
		fields := results[i]["llm"].(map[string]interface{})
		if len(fields) != 2 || fields["upstream"] != "kept" || fields[id] == nil {
			t.Fatalf("branch %s got %#v", id, fields)
		}
	}
}
