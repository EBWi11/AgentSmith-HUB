package api

import (
	"AgentSmith-HUB/plugin"
	"AgentSmith-HUB/project"
	"AgentSmith-HUB/rules_engine"
	"sort"
)

type projectUsageIndex struct {
	rulesets map[string][]string
	inputs   map[string][]string
	outputs  map[string][]string
}

// forEachConfiguredComponent visits endpoints of the applied graph without inspecting runtime instances.
func forEachConfiguredComponent(p *project.Project, visit func(kind, id, pns string)) {
	if p == nil || p.Testing {
		return
	}
	for _, node := range p.BackUpFlowNodes {
		visit(node.FromType, node.FromID, node.FromPNS)
		visit(node.ToType, node.ToID, node.ToPNS)
	}
}

func buildProjectUsageIndex() projectUsageIndex {
	index := projectUsageIndex{
		rulesets: make(map[string][]string),
		inputs:   make(map[string][]string),
		outputs:  make(map[string][]string),
	}

	project.ForEachProject(func(projectID string, p *project.Project) bool {
		forEachConfiguredComponent(p, func(kind, id, _ string) {
			switch kind {
			case "INPUT":
				index.inputs[id] = appendUsageID(index.inputs[id], projectID)
			case "OUTPUT":
				index.outputs[id] = appendUsageID(index.outputs[id], projectID)
			case "RULESET":
				index.rulesets[id] = appendUsageID(index.rulesets[id], projectID)
			}
		})
		return true
	})

	sortUsageIndex(index.rulesets)
	sortUsageIndex(index.inputs)
	sortUsageIndex(index.outputs)
	return index
}

// Each project or ruleset's references are visited together.
func appendUsageID(ids []string, id string) []string {
	if len(ids) == 0 || ids[len(ids)-1] != id {
		return append(ids, id)
	}
	return ids
}

func buildPluginUsageIndex(includeUsage bool) map[string][]string {
	index := make(map[string][]string)
	if !includeUsage {
		return index
	}
	project.ForEachRuleset(func(rulesetID string, r *rules_engine.Ruleset) bool {
		forEachRulesetPluginCall(r, func(name, _, _ string) {
			index[name] = appendUsageID(index[name], rulesetID)
		})
		return true
	})
	sortUsageIndex(index)
	return index
}

// forEachRulesetPluginCall inspects the same resolved operators used at runtime.
func forEachRulesetPluginCall(r *rules_engine.Ruleset, visit func(name, kind, ruleID string)) {
	if r == nil {
		return
	}
	for _, rule := range r.Rules {
		record := func(p *plugin.Plugin, kind string) {
			if p != nil {
				visit(p.Name, kind, rule.ID)
			}
		}
		checks := func(nodes []rules_engine.CheckNodes) {
			for _, node := range nodes {
				record(node.Plugin, "checknode")
			}
		}
		for _, node := range rule.CheckMap {
			record(node.Plugin, "checknode")
		}
		for _, checklist := range rule.ChecklistMap {
			checks(checklist.CheckNodes)
		}
		for _, iterator := range rule.IteratorMap {
			checks(iterator.CheckNodes)
			for _, checklist := range iterator.Checklists {
				checks(checklist.CheckNodes)
			}
		}
		for _, sequence := range rule.SequenceMap {
			for _, event := range sequence.Events {
				checks(event.CheckNodes)
				for _, checklist := range event.Checklists {
					checks(checklist.CheckNodes)
				}
				for _, op := range event.Appends {
					record(op.Plugin, "append")
				}
			}
		}
		for _, op := range rule.AppendsMap {
			record(op.Plugin, "append")
		}
		for _, op := range rule.ModifyMap {
			record(op.Plugin, "modify")
		}
		for _, op := range rule.PluginMap {
			record(op.Plugin, "condition")
		}
	}
}

func sortUsageIndex(index map[string][]string) {
	for key := range index {
		sort.Strings(index[key])
	}
}
