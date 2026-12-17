package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"AgentSmith-HUB/common"
	"AgentSmith-HUB/project"
	"AgentSmith-HUB/rules_engine"
)

func TestRulesetStartupValidation(t *testing.T) {
	root := t.TempDir()
	previous := common.Config
	common.Config = &common.HubConfig{ConfigRoot: root}
	t.Cleanup(func() { common.Config = previous })
	raw, err := os.ReadFile("rules_engine/testdata/parity/legacy.xml")
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(root, "ruleset", "audit")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"startup_valid", "startup_invalid"} {
		t.Cleanup(func() { project.DeleteRuleset(id); common.DeleteRawConfig("ruleset", id) })
		xml := string(raw)
		if id == "startup_invalid" {
			xml = strings.Replace(xml, "60s", "1s", 1)
		}
		if err := os.WriteFile(filepath.Join(dir, id+".xml"), []byte(xml), 0600); err != nil {
			t.Fatal(err)
		}
	}
	loadLocalComponents()
	for _, id := range []string{"startup_valid", "startup_invalid"} {
		rs, ok := project.GetRuleset(id)
		if !ok || rs.RawConfig == "" {
			t.Fatalf("missing %s", id)
		}
		valid := id == "startup_valid"
		if (rs.Err == nil) != valid || (rs.Status == common.StatusError) == valid {
			t.Fatalf("%s: %v", id, rs.Err)
		}
		if err := rules_engine.Verify(rs.Path, ""); (err == nil) != valid {
			t.Fatalf("verify %s: %v", id, err)
		}
		if _, err := rules_engine.NewFromExisting(rs, "INPUT.in.RULESET."+id); (err == nil) != valid {
			t.Fatalf("restart %s: %v", id, err)
		}
	}
}
