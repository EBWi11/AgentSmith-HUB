package rules_engine

import (
	"AgentSmith-HUB/common"
	"sync"
	"testing"
)

func TestDynamicReferencesFollowEventMutations(t *testing.T) {
	const config = `<root type="DETECTION" name="Mutations">
		<rule id="modify" name="Modify">
			<check type="EQU" field="before">_$state</check>
			<modify field="state">new</modify>
			<check type="EQU" field="after">_$state</check>
		</rule>
		<rule id="original" name="Original">
			<check type="EQU" field="before">_$state</check>
		</rule>
		<rule id="append" name="Append">
			<append field="before_append">_$added</append>
			<append field="added">new</append>
			<check type="EQU" field="after">_$added</check>
		</rule>
		<rule id="delete" name="Delete">
			<check type="EQU" field="before">_$state</check>
			<del>state</del>
			<append field="after_delete">_$state</append>
		</rule>
	</root>`

	rs, err := NewRuleset("", config, "mutations")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(rs.cleanup)
	event := map[string]interface{}{"state": "old", "before": "old", "after": "new"}
	results := rs.EngineCheck(event)
	if len(results) != 4 {
		t.Fatalf("got %d hits, want four with values scoped to their current rule", len(results))
	}
	if results[0]["state"] != "new" || results[1]["state"] != "old" || results[2]["added"] != "new" || results[3]["after_delete"] != "_$state" {
		t.Fatalf("unexpected mutation results: %#v", results)
	}
	if event["state"] != "old" || event["added"] != nil {
		t.Fatalf("original event was modified: %#v", event)
	}
}

func TestPluginFieldArgumentsStayLocalToTheEvent(t *testing.T) {
	args := []*PluginArg{{Type: 1, Value: "id"}}
	var workers sync.WaitGroup
	for i := range 16 {
		workers.Go(func() {
			for range 64 {
				value := GetPluginRealArgs(args, map[string]interface{}{"id": i}, make(map[string]common.CheckCoreCache))
				if value[0] != i {
					t.Errorf("event %d received another event's plugin argument %v", i, value[0])
					return
				}
			}
		})
	}
	workers.Wait()
	if args[0].RealValue != nil {
		t.Fatal("shared plugin argument was mutated")
	}
}
