package plugin

import (
	"fmt"
	"runtime"
	"testing"
	"time"
)

const benchCheck = `package plugin
import "strings"
func Eval(ip string) (bool,error) { return strings.HasPrefix(ip,"10."),nil }`

func BenchmarkYaegi(b *testing.B) {
	b.Run("verify", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			if err := Verify("", benchCheck, "bench"); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("load", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			if _, err := NewTestPlugin("", benchCheck, "bench", YAEGI_PLUGIN); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("check", func(b *testing.B) {
		p, err := NewTestPlugin("", benchCheck, "bench", YAEGI_PLUGIN)
		if err != nil {
			b.Fatal(err)
		}
		b.ReportAllocs()
		for b.Loop() {
			if ok, err := p.FuncEvalCheckNode("10.1.2.3"); err != nil || !ok {
				b.Fatal(err)
			}
		}
	})
	b.Run("enrich", func(b *testing.B) {
		p, err := NewTestPlugin("../../config/plugin/addAssetInfo.go", "", "bench", YAEGI_PLUGIN)
		if err != nil {
			b.Fatal(err)
		}
		b.ReportAllocs()
		for b.Loop() {
			if v, ok, err := p.FuncEvalOther("8.8.8.8"); err != nil || !ok || v.(map[string]any)["type"] != "dns server" {
				b.Fatal(err)
			}
		}
	})
}

// Keep these benchmarks independent of the Yaegi API so the exact same
// workloads run against the old and new implementations.
func BenchmarkYaegiTriage(b *testing.B) {
	const source = `package plugin
import "strings"
func Eval(event map[string]interface{})(interface{},bool,error){
	score:=0
	for _,item:=range event["indicators"].([]interface{}) {
		text:=strings.ToLower(item.(string))
		if strings.HasPrefix(text,"login:") {score++}
		if strings.Contains(text,":admin") {score+=3}
		if strings.HasSuffix(text,":failure") {score+=2}
	}
	return score,score>=10,nil
}`
	p, err := NewTestPlugin("", source, "triage", YAEGI_PLUGIN)
	if err != nil {
		b.Fatal(err)
	}
	data := map[string]any{"indicators": []any{"Login:admin:failure", "login:admin:failure", "login:user:success", "logout:guest", "login:guest:failure"}}
	b.ReportAllocs()
	for b.Loop() {
		if v, ok, err := p.FuncEvalOther(data); err != nil || !ok || v != 16 {
			b.Fatalf("unexpected result %v %t %v", v, ok, err)
		}
	}
}

// Run alone with -benchtime=1x in a fresh process. This includes the shared
// standard library loading cost, which a warm benchmark amortizes away.
func BenchmarkPluginResident(b *testing.B) {
	if b.N != 1 {
		b.Skip("use -benchtime=1x")
	}
	heap := func() int64 {
		runtime.GC()
		var m runtime.MemStats
		runtime.ReadMemStats(&m)
		return int64(m.HeapAlloc)
	}
	var live []*Plugin
	base := heap()
	start := time.Now()
	for i := range 32 {
		p, err := NewTestPlugin("", benchCheck, fmt.Sprintf("check%d", i), YAEGI_PLUGIN)
		if err != nil {
			b.Fatal(err)
		}
		live = append(live, p)
		if i == 0 {
			b.ReportMetric(float64(time.Since(start).Microseconds()), "us/first")
			b.ReportMetric(float64(heap()-base)/1024, "KiB/first")
		}
	}
	b.ReportMetric(float64(heap()-base)/1024, "KiB/32")
	runtime.KeepAlive(live)
}
