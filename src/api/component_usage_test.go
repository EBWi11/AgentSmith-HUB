package api

import (
	"AgentSmith-HUB/agent"
	"AgentSmith-HUB/common"
	"AgentSmith-HUB/input"
	"AgentSmith-HUB/output"
	"AgentSmith-HUB/project"
	"AgentSmith-HUB/rules_engine"
	"AgentSmith-HUB/skill"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"testing"

	"github.com/labstack/echo/v4"
)

func TestViewUsageIncludesStoppedProjects(t *testing.T) {
	const (
		inputID   = "usage.input"
		outputID  = "usage.output"
		rulesetID = "usage.ruleset"
		agentID   = "usage.agent"
		skillID   = "usage.skill"
		projectID = "usage-project"
		agentOnly = "usage-agent-only"
		pluginID  = "isPrivateIP" // The built-in has no source payload.
	)
	previousConfig := common.Config
	common.Config = &common.HubConfig{ConfigRoot: t.TempDir(), LocalIP: "usage-node", LLMApiKey: "fixture"}
	t.Cleanup(func() { common.Config = previousConfig })
	t.Cleanup(project.SetProjectConfigStoreForTest(func(string, string) error { return nil }))

	source := &input.Input{Id: inputID}
	sink, err := output.NewOutput("", "type: print", outputID)
	if err != nil {
		t.Fatal(err)
	}
	s, err := skill.NewSkill("", "description: Fixture\ncontent: Test reference", skillID)
	if err != nil {
		t.Fatal(err)
	}
	project.SetInput(inputID, source)
	project.SetOutput(outputID, sink)
	project.SetSkill(skillID, s)
	t.Cleanup(func() {
		project.DeleteInput(inputID)
		project.DeleteOutput(outputID)
		project.DeleteSkill(skillID)
	})
	a, err := agent.NewAgent("", "system_prompt: Fixture\nskills: ["+skillID+"]\ntools: ["+pluginID+"]", agentID)
	if err != nil {
		t.Fatal(err)
	}
	const rules = `<root type="DETECTION">
		<rule id="invoke" name="Invoke">
			<check type="PLUGIN">!isPrivateIP(ip)</check>
			<checklist condition="private">
				<check id="private" type="PLUGIN">isPrivateIP(ip)</check>
			</checklist>
			<iterator type="ANY" field="ips" variable="it">
				<check type="PLUGIN">isPrivateIP(it)</check>
			</iterator>
			<append type="PLUGIN" field="private">isPrivateIP(ip)</append>
			<modify type="PLUGIN" field="private">isPrivateIP(ip)</modify>
			<plugin>isPrivateIP(ip)</plugin>
		</rule>
		<rule id="mention" name="Mention">
			<check type="INCL" field="message">isPrivateIP(ip)</check>
		</rule>
	</root>`
	ruleset, err := rules_engine.NewRuleset("", rules, rulesetID)
	if err != nil {
		t.Fatal(err)
	}
	project.SetAgent(agentID, a)
	project.SetRuleset(rulesetID, ruleset)
	t.Cleanup(func() {
		project.DeleteAgent(agentID)
		project.DeleteRuleset(rulesetID)
	})
	p, err := project.NewProject("", "content: |\n  INPUT."+inputID+" -> RULESET."+rulesetID+
		"\n  RULESET."+rulesetID+" -> AGENT."+agentID+
		"\n  RULESET."+rulesetID+" -> OUTPUT."+outputID+
		"\n  AGENT."+agentID+" -> OUTPUT."+outputID, projectID, false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		for _, id := range []string{projectID, agentOnly} {
			project.DeleteProject(id)
			project.DeleteProjectNew(id)
			common.DeleteRawConfig("project", id)
		}
	})
	other, err := project.NewProject("", "content: |\n  INPUT."+inputID+" -> AGENT."+agentID+
		"\n  AGENT."+agentID+" -> OUTPUT."+outputID, agentOnly, false)
	if err != nil {
		t.Fatal(err)
	}
	// Unapplied replacements cannot remove or add a reference in usage results.
	project.SetProjectNew(projectID, "content: INPUT.unapplied -> OUTPUT.unapplied")
	other.FlowNodes = nil

	e := echo.New()
	registerSharedReadRoutes(e.Group(""))
	read := func(t *testing.T, path string, result any) {
		t.Helper()
		res := httptest.NewRecorder()
		e.ServeHTTP(res, httptest.NewRequest(http.MethodGet, path, nil))
		if res.Code != http.StatusOK {
			t.Fatalf("%s: HTTP %d: %s", path, res.Code, res.Body)
		}
		if err := json.Unmarshal(res.Body.Bytes(), result); err != nil {
			t.Fatal(err)
		}
	}

	assertUsage := func(t *testing.T, status common.Status) {
		t.Helper()
		for kind, id := range map[string]string{"inputs": inputID, "outputs": outputID, "rulesets": rulesetID, "agents": agentID, "skills": skillID} {
			var result struct{ Usage []componentUsage }
			read(t, "/component-usage/"+kind+"/"+id, &result)
			byProject := make(map[string]componentUsage)
			for _, entry := range result.Usage {
				if _, duplicate := byProject[entry.ID]; duplicate || entry.ProjectNodeSequence == "" {
					t.Fatalf("%s: duplicate or missing sequence in %+v", kind, result.Usage)
				}
				byProject[entry.ID] = entry
			}
			if byProject[projectID].Status != status || byProject[projectID].Type != "project" ||
				(kind != "rulesets" && byProject[agentOnly].Status != common.StatusStopped) {
				t.Fatalf("%s: unexpected usage %+v", kind, result.Usage)
			}
		}
		var pluginResult struct{ Usage PluginUsageInfo }
		read(t, "/plugins/"+pluginID+"/usage", &pluginResult)
		u := pluginResult.Usage
		if u.TotalUsage != 6 || !reflect.DeepEqual(u.UsedByAgents, []string{agentID}) ||
			len(u.UsedByRulesets) != 1 || !reflect.DeepEqual(u.UsedByRulesets[0].RuleIDs, []string{"invoke"}) ||
			!reflect.DeepEqual(u.UsedByRulesets[0].UsageTypes, []string{"append", "checknode", "condition", "modify"}) {
			t.Fatalf("plugin usage: %+v", u)
		}
		want := []ProjectUsageInfo{
			{ProjectID: agentOnly, ProjectStatus: common.StatusStopped, RulesetIDs: []string{}, AgentIDs: []string{agentID}},
			{ProjectID: projectID, ProjectStatus: status, RulesetIDs: []string{rulesetID}, AgentIDs: []string{agentID}},
		}
		if !reflect.DeepEqual(u.UsedByProjects, want) {
			t.Fatalf("plugin projects = %+v, want %+v", u.UsedByProjects, want)
		}
		if got := buildProjectUsageIndex().rulesets[rulesetID]; !reflect.DeepEqual(got, []string{projectID}) {
			t.Fatalf("ruleset list usage index = %v", got)
		}
		if got := buildPluginUsageIndex(true)[pluginID]; !reflect.DeepEqual(got, []string{rulesetID}) {
			t.Fatalf("plugin list usage index = %v", got)
		}

		var components struct{ TotalComponents int }
		read(t, "/project-components/"+projectID, &components)
		var sequences struct {
			Data map[string]map[string][]string
		}
		read(t, "/project-component-sequences/"+projectID, &sequences)
		if components.TotalComponents != 4 || len(sequences.Data["output"][outputID]) != 1 {
			t.Fatalf("project details: %+v, sequences: %+v", components, sequences)
		}
	}
	assertUsage(t, common.StatusStopped)
	// Verify an error-state project with no runtime instances and no configured usage for drafts.
	p.Status = common.StatusError
	p.FlowNodes = nil
	assertUsage(t, common.StatusError)
	p.Status = common.StatusStopped
	var unused struct{ Usage []componentUsage }
	read(t, "/component-usage/inputs/unapplied", &unused)
	if len(unused.Usage) != 0 {
		t.Fatalf("draft references leaked into applied usage: %+v", unused.Usage)
	}

	t.Run("start-stop", func(t *testing.T) {
		redisAddr := os.Getenv("HUB_TEST_REDIS_ADDR")
		if redisAddr == "" {
			t.Skip("set HUB_TEST_REDIS_ADDR to a disposable Redis instance")
		}
		if err := common.RedisInit(redisAddr, ""); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if p.GetStatus() == common.StatusRunning {
				_ = p.Stop(true)
			}
		})
		if err := source.StartForTesting(); err != nil {
			t.Fatal(err)
		}
		source.SetStatus(common.StatusRunning, nil)
		if err := p.Start(true); err != nil {
			t.Fatal(err)
		}
		assertUsage(t, common.StatusRunning)
		if err := p.Stop(true); err != nil {
			t.Fatal(err)
		}
		if len(p.FlowNodes) != 0 || len(p.Rulesets) != 0 {
			t.Fatal("runtime instances were not cleaned up")
		}
		assertUsage(t, common.StatusStopped)
	})
}
