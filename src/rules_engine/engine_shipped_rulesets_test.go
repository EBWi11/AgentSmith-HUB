package rules_engine

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"AgentSmith-HUB/plugin"
)

// Validate complete runnable configurations with their actual plugin contracts.
func TestShippedRulesetsSurviveGrammarTightening(t *testing.T) {
	for _, name := range []string{"checkSuspiciousIPs", "pushMsgToTeams"} {
		if _, exists := plugin.GetPlugin(name); exists {
			continue
		}
		if err := plugin.NewPlugin("../../config/plugin/"+name+".go", "", name, plugin.YAEGI_PLUGIN); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { plugin.PluginsMu.Lock(); delete(plugin.Plugins, name); plugin.PluginsMu.Unlock() })
	}
	for _, dir := range []string{"../../config/ruleset", "../../demo/config/ruleset", "testdata/rulesets"} {
		count := 0
		err := filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if entry.IsDir() || filepath.Ext(path) != ".xml" {
				return nil
			}
			count++
			t.Run(path, func(t *testing.T) {
				data, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				if err := Verify(path, ""); err != nil {
					t.Fatal(err)
				}
				rs, err := NewRuleset("", string(data), entry.Name())
				if err != nil {
					t.Fatal(err)
				}
				defer rs.cleanup()
				if rs.RulesCount == 0 {
					t.Fatal("expected at least one rule")
				}
			})
			return nil
		})
		if err != nil || count == 0 {
			t.Fatalf("fixtures in %s: %d rulesets, %v", dir, count, err)
		}
	}
}

func TestSyntaxReferenceRulesets(t *testing.T) {
	data, err := os.ReadFile("ruleset_demo.xml")
	if err != nil {
		t.Fatal(err)
	}
	if err := Verify("", string(data)); err != nil {
		t.Error(err)
	}
	// The standalone EXCLUDE example is embedded in a trailing XML comment.
	start := strings.Index(string(data), `<root type="EXCLUDE"`)
	end := strings.LastIndex(string(data), "</root>")
	if start < 0 || end < start {
		t.Fatal("missing EXCLUDE example")
	}
	if err := Verify("", string(data[start:end+len("</root>")])); err != nil {
		t.Error(err)
	}
}
