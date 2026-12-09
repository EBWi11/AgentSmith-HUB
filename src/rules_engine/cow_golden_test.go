package rules_engine

// Differential gate for the copy-on-write work.
//
// It captures the exact output of every shipped ruleset over its shipped event
// corpus. The golden file is produced once from the pre-COW implementation and
// then compared on every run, so any change in emitted values fails loudly.
//
//	COW_GOLDEN_WRITE=1 go test ./rules_engine -run TestCowDifferentialGolden
//	go test ./rules_engine -run TestCowDifferentialGolden
//
// The file lives in testdata so the comparison is reproducible without the old
// build: testdata/golden/cow_outputs.json.

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

const cowGoldenWriteEnv = "COW_GOLDEN_WRITE"

func cowGoldenPath() string { return testdataJoin("golden/cow_outputs.json") }

type cowGoldenScenario struct {
	name  string
	build func(tb testing.TB) *Ruleset
	load  func(tb testing.TB) []map[string]interface{}
}

func cowGoldenScenarios() []cowGoldenScenario {
	return []cowGoldenScenario{
		{
			name:  "tps_composite",
			build: func(tb testing.TB) *Ruleset { return loadBuiltRulesetFromTestdata(tb, "rulesets/tps_composite.xml") },
			load: func(tb testing.TB) []map[string]interface{} {
				return loadEventsFromTestdataJSON(tb, "events/tps_composite_events.json")
			},
		},
		{
			name:  "full_coverage",
			build: func(tb testing.TB) *Ruleset { return loadBuiltRulesetFromTestdata(tb, "rulesets/full_coverage.xml") },
			load: func(tb testing.TB) []map[string]interface{} {
				return loadEventsFromTestdataJSON(tb, "events/full_coverage_events.json")
			},
		},
		{
			name: "full_coverage_cep",
			build: func(tb testing.TB) *Ruleset {
				return loadBuiltRulesetFromTestdata(tb, "rulesets/full_coverage_cep.xml")
			},
			load: func(tb testing.TB) []map[string]interface{} {
				return loadEventsFromTestdataJSONL(tb, "events/full_coverage_cep_events.jsonl")
			},
		},
		{
			name: "full_coverage_exclude",
			build: func(tb testing.TB) *Ruleset {
				return loadBuiltRulesetFromTestdata(tb, "rulesets/full_coverage_exclude.xml")
			},
			load: func(tb testing.TB) []map[string]interface{} {
				return loadEventsFromTestdataJSON(tb, "events/full_coverage_exclude_events.json")
			},
		},
	}
}

func collectCowGolden(tb testing.TB) map[string][]string {
	tb.Helper()
	collected := make(map[string][]string, len(cowGoldenScenarios()))
	for _, scenario := range cowGoldenScenarios() {
		rs := scenario.build(tb)
		events := scenario.load(tb)
		outputs := make([]string, 0, len(events))
		for _, event := range events {
			for _, result := range rs.EngineCheck(mustDeepCopy(tb, event)) {
				outputs = append(outputs, canonicalJSON(tb, result))
			}
		}
		collected[scenario.name] = outputs
	}
	return collected
}

func TestCowDifferentialGolden(t *testing.T) {
	got := collectCowGolden(t)

	if os.Getenv(cowGoldenWriteEnv) == "1" {
		encoded, err := json.MarshalIndent(got, "", "  ")
		if err != nil {
			t.Fatalf("encode golden: %v", err)
		}
		if err := os.MkdirAll(filepath.Dir(cowGoldenPath()), 0o755); err != nil {
			t.Fatalf("create golden dir: %v", err)
		}
		if err := os.WriteFile(cowGoldenPath(), append(encoded, '\n'), 0o644); err != nil {
			t.Fatalf("write golden: %v", err)
		}
		t.Logf("wrote golden with %d scenarios to %s", len(got), cowGoldenPath())
		return
	}

	raw, err := os.ReadFile(cowGoldenPath())
	if err != nil {
		t.Fatalf("read golden (run with %s=1 to create it): %v", cowGoldenWriteEnv, err)
	}
	var want map[string][]string
	if err := json.Unmarshal(raw, &want); err != nil {
		t.Fatalf("decode golden: %v", err)
	}
	if len(got) != len(want) {
		t.Fatalf("scenario count = %d, want %d", len(got), len(want))
	}
	for name, wantOutputs := range want {
		gotOutputs, ok := got[name]
		if !ok {
			t.Fatalf("scenario %q missing from run", name)
		}
		if len(gotOutputs) != len(wantOutputs) {
			t.Fatalf("%s: %d outputs, want %d", name, len(gotOutputs), len(wantOutputs))
		}
		for i := range wantOutputs {
			if gotOutputs[i] != wantOutputs[i] {
				t.Fatalf("%s: output %d changed\nwant: %s\ngot:  %s", name, i, wantOutputs[i], gotOutputs[i])
			}
		}
	}
}
