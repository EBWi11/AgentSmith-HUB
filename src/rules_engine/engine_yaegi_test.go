package rules_engine

import (
	"AgentSmith-HUB/plugin"
	"testing"
)

func TestYaegiRulePipeline(t *testing.T) {
	for name, source := range map[string]string{
		"yCheck": `package plugin
func Eval(x string)(bool,error){return x=="login",nil}`,
		"yEnrich": `package plugin
func Eval(event map[string]any, tags ...string)(any,bool,error){
	event["stage"]="changed"
	return map[string]any{"actor":event["actor"],"tag":tags[1]},true,nil
}`,
	} {
		if err := plugin.NewPlugin("", source, name, plugin.YAEGI_PLUGIN); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { plugin.PluginsMu.Lock(); delete(plugin.Plugins, name); plugin.PluginsMu.Unlock() })
	}
	raw := `<root type="DETECTION"><rule id="audit">
	<checklist condition="valid and not blocked">
		<check type="PLUGIN" id="valid">yCheck(kind)</check>
		<check type="EQU" id="blocked" field="blocked">true</check>
	</checklist>
	<append type="PLUGIN" field="meta">yEnrich(_$ORIDATA,"user","review")</append>
	<check type="EQU" field="meta.tag">review</check>
	<check type="EQU" field="meta.actor">_$actor</check>
	</rule></root>`
	rs, err := verifyAndLoad(t, raw)
	if err != nil {
		t.Fatal(err)
	}
	event := map[string]any{"kind": "login", "actor": "alice", "stage": "original"}
	out := rs.EngineCheck(event)
	if len(out) != 1 || out[0]["stage"] != "original" || event["stage"] != "original" || event["meta"] != nil {
		t.Fatal(event, out)
	}
	event["blocked"] = true
	if hits := rs.EngineCheck(event); len(hits) != 0 {
		t.Fatal(hits)
	}
}
