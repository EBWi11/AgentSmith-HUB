package plugin

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestYaegiShippedPlugins(t *testing.T) {
	t.Setenv("PATH", t.TempDir()) // No go binary in the release environment.
	files, err := filepath.Glob("../../config/plugin/*.go")
	if err != nil || len(files) == 0 {
		t.Fatal("missing plugin examples", err)
	}
	for _, path := range files {
		name := strings.TrimSuffix(filepath.Base(path), ".go")
		t.Run(name, func(t *testing.T) {
			params, kind, err := Inspect(path, "", name)
			if err != nil {
				t.Fatal(err)
			}
			p, err := NewTestPlugin(path, "", name, YAEGI_PLUGIN)
			if err != nil {
				t.Fatal(err)
			}
			defer p.CloseTest()
			if kind != p.ReturnType || !reflect.DeepEqual(params, p.Parameters) {
				t.Fatalf("metadata differs: %s %+v vs %s %+v", kind, params, p.ReturnType, p.Parameters)
			}
			switch name {
			case "addAssetInfo":
				v, ok, err := p.FuncEvalOther("8.8.8.8")
				if err != nil || !ok || v.(map[string]any)["type"] != "dns server" {
					t.Fatal(v, ok, err)
				}
			case "checkSuspiciousIPs":
				for ip, want := range map[string]bool{"1.2.3.4": true, "127.0.0.1": false} {
					if ok, err := p.FuncEvalCheckNode(ip); err != nil || ok != want {
						t.Fatal(ip, ok, err)
					}
				}
			case "pushMsgToDiscord", "pushMsgToLark", "pushMsgToTeams":
				var calls atomic.Int32
				s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					b, err := io.ReadAll(r.Body)
					if err != nil || r.Method != "POST" || !strings.Contains(string(b), "example-42") {
						t.Errorf("unexpected webhook request %s %s: %v", r.Method, b, err)
					}
					calls.Add(1)
					w.WriteHeader(http.StatusOK)
				}))
				defer s.Close()
				args := []any{s.URL + "?channel=demo"}
				if name == "pushMsgToLark" {
					args = append(args, "sample")
				}
				args = append(args, map[string]any{"alert": "example-42"})
				if ok, err := p.FuncEvalCheckNode(args...); err != nil || !ok || calls.Load() != 1 {
					t.Fatal(ok, err, calls.Load())
				}
			case "pushUrentAlertByLark":
				if ok, err := p.FuncEvalCheckNode("demo"); ok || err == nil || !strings.Contains(err.Error(), "7 arguments") {
					t.Fatal(ok, err)
				}
			}
		})
	}
}

func TestYaegiVerifyIsReadOnly(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("TMPDIR", dir)
	marker := filepath.Join(dir, "called")
	raw := fmt.Sprintf(`package plugin
import "os"
var err = os.WriteFile(%q, []byte("called"),0600)
func init(){panic("refuse install")}
func Eval() (bool,error) { return false,err }`, marker)
	if err := Verify("", raw, "probe"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := Inspect("", raw, "probe"); err != nil {
		t.Fatal(err)
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
		t.Fatal("verification ran user code", entries, err)
	}
	if _, err := NewTestPlugin("", raw, "probe", YAEGI_PLUGIN); err == nil || !strings.Contains(err.Error(), "refuse install") {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(marker); err != nil || string(b) != "called" {
		t.Fatalf("initializer: %s %v", b, err)
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 1 {
		t.Fatal("temporary module left over", entries, err)
	}
}

func TestYaegiStateAndCancellation(t *testing.T) {
	const raw = `package plugin
import ("sync"; "time"; "errors")
var mu sync.Mutex
var count int
func Eval(op string)(any,bool,error){
	switch op{
	case "panic":panic("boom")
	case "error":return "partial",false,errors.New("failed")
	case "sleep":time.Sleep(5*time.Second)
	}
	mu.Lock(); defer mu.Unlock()
	count++
	return count,true,nil
}`
	p, err := NewTestPlugin("", raw, "state", YAEGI_PLUGIN)
	if err != nil {
		t.Fatal(err)
	}
	if v, ok, err := p.FuncEvalOther("error"); v != "partial" || ok || err == nil || err.Error() != "failed" {
		t.Fatal(v, ok, err)
	}
	if _, ok, err := p.FuncEvalOther("panic"); err == nil || ok || !strings.Contains(err.Error(), "boom") {
		t.Fatal(ok, err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	start := time.Now()
	if _, ok, err := p.FuncEvalOtherContext(ctx, "sleep"); ok || !errors.Is(err, context.DeadlineExceeded) || time.Since(start) > 2*time.Second {
		t.Fatal(ok, err, time.Since(start))
	}
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			for range 50 {
				if _, ok, err := p.FuncEvalOther("next"); err != nil || !ok {
					t.Error(ok, err)
					return
				}
			}
		})
	}
	wg.Wait()
	if v, ok, err := p.FuncEvalOther("next"); v != 401 || !ok || err != nil {
		t.Fatal(v, ok, err)
	}
}

func TestYaegiVariadic(t *testing.T) {
	for _, tc := range []struct {
		body string
		args []any
		want any
	}{
		{`func Eval(a,b string, xs ...int)(any,bool,error){return a+b,true,nil}`, []any{"a", "b"}, "ab"},
		{`func Eval(a,b string, xs ...int)(any,bool,error){return xs[1]+xs[0],true,nil}`, []any{"a", "b", 4, 3}, 7},
		{`func Eval(xs ...any)(any,bool,error){return xs[0].(map[string]any)["k"],true,nil}`, []any{map[string]any{"k": "abc"}, true}, "abc"},
		{`const HubVariadicEval=1; func Eval(xs ...string)(any,bool,error){return HubVariadicEval+len(xs),true,nil}`, []any{"ok"}, 2},
		{`func Eval(xs ...interface{})(interface{},bool,error){return len(xs),true,nil}`, nil, 0},
	} {
		p, err := NewTestPlugin("", "package plugin\n"+tc.body, "variadic", YAEGI_PLUGIN)
		if err != nil {
			t.Fatal(err)
		}
		if v, ok, err := p.FuncEvalOther(tc.args...); err != nil || !ok || v != tc.want {
			t.Errorf("%s: %v %t %v", tc.body, v, ok, err)
		}
	}
}

func TestYaegiRejectsInvalidBeforeInit(t *testing.T) {
	for _, tc := range []struct{ name, source, why string }{
		{"bad result", "type Flag string; func Eval()(Flag,error){return \"\",nil}", "must return"},
		{"generic entry", "func Eval[T any](v T)(bool,error){return true,nil}", "type parameters"},
		{"unresolved", "func Eval()(bool,error){return unknown,nil}", "undefined"},
		{"bridge", `import "AgentSmith-HUB/pluginapi/internal/bridge"; func Eval()(bool,error){return true,nil}`, "external package"},
		{"restricted", `import "os/exec"; func Eval()(bool,error){return true,nil}`, "unavailable"},
		{"Redis args", `import "AgentSmith-HUB/pluginapi/redis"; func Eval()(bool,error){_,err:=redis.Get(1); return true,err}`, "cannot use"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := "package plugin\n" + tc.source
			_, _, inspect := Inspect("", raw, "invalid")
			_, load := NewTestPlugin("", raw, "invalid", YAEGI_PLUGIN)
			for _, err := range []error{Verify("", raw, "invalid"), inspect, load} {
				if err == nil || !strings.Contains(err.Error(), tc.why) {
					t.Fatalf("expected %q, got %v", tc.why, err)
				}
			}
		})
	}
}

func TestYaegiRedisNamespaceAcrossVMs(t *testing.T) {
	const raw = `package plugin
import r "AgentSmith-HUB/pluginapi/redis"
var initial,_=r.Get("init")
func Eval()(any,bool,error){
	v,err:=r.Get("eval")
	return initial+"/"+v,true,err
}`
	old := pluginRedisGet
	pluginRedisGet = func(key string) (string, error) { return key, nil }
	defer func() { pluginRedisGet = old }()
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Go(func() {
			name := fmt.Sprintf("scope%d", i)
			p, err := NewTestPlugin("", raw, name, YAEGI_PLUGIN)
			if err != nil {
				t.Error(err)
				return
			}
			defer p.CloseTest()
			want := "plugin:" + name + ":init/plugin:" + name + ":eval"
			for range 20 {
				if v, ok, err := p.FuncEvalOther(); v != want || !ok || err != nil {
					t.Errorf("expected %s, got %v %t %v", want, v, ok, err)
					return
				}
			}
		})
	}
	wg.Wait()
}

func TestYaegiHotReload(t *testing.T) {
	const name = "yaegi_reload_probe"
	t.Cleanup(func() { PluginsMu.Lock(); delete(Plugins, name); PluginsMu.Unlock() })
	raw := func(rev string) string {
		return fmt.Sprintf(`package plugin
func Eval()(any,bool,error){return %q,true,nil}`, rev)
	}
	if err := NewPlugin("", raw("v1"), name, YAEGI_PLUGIN); err != nil {
		t.Fatal(err)
	}
	old, _ := GetPlugin(name)
	rejected := errors.New("commit failed")
	if err := InstallPlugin("", raw("discard"), name, YAEGI_PLUGIN, func() error { return rejected }); !errors.Is(err, rejected) {
		t.Fatal(err)
	}
	if current, _ := GetPlugin(name); current != old {
		t.Fatal("failed commit replaced the live instance")
	}
	if err := NewPlugin("", raw("v2"), name, YAEGI_PLUGIN); err != nil {
		t.Fatal(err)
	}
	current, _ := GetPlugin(name)
	for p, want := range map[*Plugin]string{old: "v1", current: "v2"} {
		if got, ok, err := p.FuncEvalOther(); err != nil || !ok || got != want {
			t.Fatal(got, ok, err)
		}
		if _, _, err := p.FuncEvalOther("extra"); err == nil {
			t.Fatal("accepted excess argument")
		}
		if p.GetSuccessIncrementAndUpdate() != 1 || p.GetFailureIncrementAndUpdate() != 1 {
			t.Fatal("incorrect statistics")
		}
	}
}

func TestYaegiReplaceDuringCall(t *testing.T) {
	const name = "yaegi_inflight"
	t.Cleanup(func() { PluginsMu.Lock(); delete(Plugins, name); PluginsMu.Unlock() })
	started, release := make(chan struct{}), make(chan struct{})
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		<-release
		w.WriteHeader(http.StatusOK)
	}))
	defer s.Close()
	unblock := sync.OnceFunc(func() { close(release) })
	defer unblock()
	const src = `package plugin
import "net/http"
func Eval(url string)(any,bool,error){
	r,err:=http.Get(url)
	if err!=nil{return nil,false,err}
	defer r.Body.Close()
	return "old",true,nil
}`
	if err := NewPlugin("", src, name, YAEGI_PLUGIN); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		p, _ := GetPlugin(name)
		v, ok, err := p.FuncEvalOther(s.URL)
		if v != "old" || !ok || err != nil {
			done <- fmt.Errorf("in-flight Eval: %v %v %v", v, ok, err)
			return
		}
		done <- nil
	}()
	select {
	case <-started:
	case err := <-done:
		t.Fatal("request did not reach test server", err)
	case <-time.After(5 * time.Second):
		t.Fatal("timeout starting request")
	}
	if err := NewPlugin("", `package plugin
func Eval(url string)(any,bool,error){return "new",true,nil}`, name, YAEGI_PLUGIN); err != nil {
		t.Fatal(err)
	}
	p, _ := GetPlugin(name)
	if v, ok, err := p.FuncEvalOther(s.URL); v != "new" || !ok || err != nil {
		t.Fatal(v, ok, err)
	}
	unblock()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timeout finishing request")
	}
}

func TestYaegiWrongArgument(t *testing.T) {
	p, err := NewTestPlugin("", `package plugin
func Eval(n int)(bool,error){return n==0,nil}`, "strict", YAEGI_PLUGIN)
	if err != nil {
		t.Fatal(err)
	}
	defer p.CloseTest()
	for _, arg := range []any{nil, "0", int64(0), float64(0), false} {
		if ok, err := p.FuncEvalCheckNode(arg); ok || err == nil {
			t.Errorf("accepted %T as int: %v %v", arg, ok, err)
		}
	}
	if ok, err := p.FuncEvalCheckNode(0); !ok || err != nil {
		t.Error(ok, err)
	}
}

func TestYaegiEventTypes(t *testing.T) {
	const src = `package plugin
type Event = map[string]any
type Payload = []byte
func Eval(ev Event, data ...Payload)(bool,error){return ev["k"]=="value" && string(data[0])=="ok",nil}`
	p, err := NewTestPlugin("", src, "typed", YAEGI_PLUGIN)
	if err != nil {
		t.Fatal(err)
	}
	defer p.CloseTest()
	ev := map[string]any{"k": "value"}
	for _, args := range [][]any{
		{map[string]string{"k": "value"}, []byte("ok")},
		{ev, "ok"},
		{ev, []byte("ok"), []int{1}},
		{ev, nil},
	} {
		if ok, err := p.FuncEvalCheckNode(args...); ok || err == nil || !strings.Contains(err.Error(), "Eval argument") {
			t.Errorf("%v: %v %v", args, ok, err)
		}
	}
	if ok, err := p.FuncEvalCheckNode(ev, []byte("ok")); !ok || err != nil {
		t.Error(ok, err)
	}
}
