package agent

import (
	"AgentSmith-HUB/plugin"
	"context"
	"errors"
	"testing"
	"time"
)

func TestYaegiAgentTool(t *testing.T) {
	const name = "yaegiAgentTool"
	const src = `package plugin
import "time"
func Eval(left,right string)(bool,error){
	if left=="sleep" {time.Sleep(5*time.Second)}
	return left=="a" && right=="b",nil
}`
	if err := plugin.NewPlugin("", src, name, plugin.YAEGI_PLUGIN); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { plugin.PluginsMu.Lock(); delete(plugin.Plugins, name); plugin.PluginsMu.Unlock() })
	args := map[string]any{"right": "b", "left": "a"}
	if got, err := executePlugin(t.Context(), name, args); err != nil || got != `{"match": true}` {
		t.Fatal(got, err)
	}
	args["left"] = "sleep"
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	start := time.Now()
	if _, err := executePlugin(ctx, name, args); !errors.Is(err, context.DeadlineExceeded) || time.Since(start) > 2*time.Second {
		t.Fatal(err, time.Since(start))
	}
}
