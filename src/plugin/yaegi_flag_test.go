package plugin

import (
	"flag"
	"os"
	"path/filepath"
	"testing"
)

func TestYaegiConfigRoot(t *testing.T) {
	old := flag.CommandLine
	flag.CommandLine = flag.NewFlagSet("hub", flag.ContinueOnError)
	t.Cleanup(func() { flag.CommandLine = old })
	flag.String("api_listen", "host-only", "")
	const src = `package plugin
import (
	f "flag"
	"os"
	"path/filepath"
)
func root() string {
	if opt := f.Lookup("config_root"); opt != nil { return opt.Value.String() }
	return ""
}
var early = root()
var initial string
func init(){initial = root()}
func Eval(expected, change string)(bool,error) {
	if f.Lookup("api_listen") != nil || early != expected || initial != expected || root() != expected {return false,nil}
	if expected == "" {return f.Lookup("config_root") == nil,nil}
	b,err:=os.ReadFile(filepath.Join(root(),"config.yaml"))
	if err!=nil {return false,err}
	if change!="" {if err:=f.Set("config_root",change); err!=nil{return false,err}}
	return string(b)=="fixture" && (change=="" || root()==change),nil
}`
	load := func() *Plugin {
		t.Helper()
		p, err := NewTestPlugin("", src, "config_reader", YAEGI_PLUGIN)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(p.CloseTest)
		return p
	}
	check := func(p *Plugin, expected, change string) {
		t.Helper()
		if ok, err := p.FuncEvalCheckNode(expected, change); !ok || err != nil {
			t.Fatalf("config_root lookup or isolation failed: %v", err)
		}
	}
	check(load(), "", "")
	host := flag.String("config_root", "", "")
	check(load(), "", "")
	dir := filepath.Join(t.TempDir(), "config \"测试\" \\path")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "config.yaml"), []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := flag.Set("config_root", dir); err != nil {
		t.Fatal(err)
	}
	if err := Verify("", src, "config_reader"); err != nil {
		t.Fatal(err)
	}
	a, b := load(), load()
	check(a, dir, "private")
	check(b, dir, "")
	if *host != dir {
		t.Fatal("plugin changed host flag")
	}
}
