package rules_engine

// Isolated CEP/sequence benchmark.
//
// BenchmarkRulesEngineTPS rotates four scenarios, which dilutes any single
// path. The completion-path search allocates two scratch maps per call, so it
// needs a benchmark that is not averaged against three non-CEP rulesets.

import "testing"

func loadCepSequenceScenario(b *testing.B) *rulesEngineTPSScenario {
	b.Helper()
	s := &rulesEngineTPSScenario{
		rs:     loadBuiltRulesetFromTestdata(b, "rulesets/full_coverage_cep.xml"),
		events: loadEventsFromTestdataJSONL(b, "events/full_coverage_cep_events.jsonl"),
	}
	s.warmup()
	return s
}

func BenchmarkCepSequenceScenario(b *testing.B) {
	s := loadCepSequenceScenario(b)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		s.runOne()
	}
}
