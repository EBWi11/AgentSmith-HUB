package rules_engine

import (
	"errors"
	"fmt"
	"strings"
	"testing"
)

// A receiver knows both endpoints, but must join on its own group_by tuple.
// A context-dependent comparison cannot be resolved until that tuple is known.
func TestMatrixSequenceContextJoin(t *testing.T) {
	const start = `<event id="send" group_by="tenant,src">
    <check type="EQU" field="kind">send</check>
    <append field="_@file.name">_$name</append>
  </event>`
	for _, gate := range []struct{ name, body string }{
		{"direct", `<check type="EQU" field="name">_@file.name</check>`},
		{"condition", `<checklist condition="same and not blocked">
      <check id="same" type="EQU" field="name">_@file.name</check>
      <check id="blocked" type="EQU" field="blocked">true</check>
    </checklist>`},
		{"negation", `<checklist condition="not different">
      <check id="different" type="NEQ" field="name">_@file.name</check>
    </checklist>`},
		{"alternatives", `<check type="EQU" field="name" logic="OR" delimiter="|">public|_@file.name</check>`},
	} {
		finish := `<event id="receive" group_by="tenant,dst">
    <check type="EQU" field="kind">receive</check>
    ` + gate.body + `
  </event>`
		for _, order := range []struct{ name, events string }{
			{"send first", start + finish}, {"receive first", finish + start},
		} {
			raw := `<root type="DETECTION"><rule id="transfer">
  <sequence within="1m" local_cache="true">` + order.events + `
  <condition>send -> receive</condition></sequence></rule></root>`
			for _, tc := range []struct {
				name, tenant, src, dst, file string
				want                         int
			}{
				{"same recipient", "a", "outside", "alice", "plan", 1},
				{"different recipient", "a", "alice", "bob", "plan", 0},
				{"incomplete key", "a", "alice", "", "plan", 0},
				{"other tenant", "b", "alice", "alice", "plan", 0},
				{"different file", "a", "outside", "alice", "other", 0},
			} {
				t.Run(gate.name+"/"+order.name+"/"+tc.name, func(t *testing.T) {
					rs, err := verifyAndLoad(t, raw)
					if err != nil {
						t.Fatal(err)
					}
					if hits := rs.EngineCheck(map[string]any{"kind": "send", "tenant": "a", "src": "alice", "name": "plan"}); len(hits) != 0 {
						t.Fatal(hits)
					}
					event := map[string]any{"kind": "receive", "tenant": tc.tenant, "src": tc.src, "name": tc.file, "blocked": false}
					if tc.dst != "" {
						event["dst"] = tc.dst
					}
					if hits := rs.EngineCheck(event); len(hits) != tc.want {
						t.Fatalf("want %d hits, got %v", tc.want, hits)
					}
				})
			}
		}
	}
}

func TestMatrixThresholdScopes(t *testing.T) {
	const list = `<checklist condition="rate and (rate or not rate)">TH</checklist>`
	const iter = `<iterator type="ANY" variable="it" field="items">TH</iterator>`
	const seq = `<sequence within="1m" group_by="tenant,user" local_cache="true">
    <event id="begin"><check type="EQU" field="kind">begin</check></event>
    <event id="end"><check type="EQU" field="kind">end</check>TH</event>
    <condition>begin -> end</condition>
  </sequence>`
	for _, scope := range []struct{ name, body string }{
		{"direct", "TH"},
		{"condition", list},
		{"shared", `<checklist condition="rate"/><checklist condition="not (not rate)"/>TH`},
		{"iterator", iter},
		{"iterator condition", strings.Replace(iter, "TH", list, 1)},
		{"event", seq},
		{"event condition", strings.Replace(seq, "TH", list, 1)},
	} {
		t.Run(scope.name, func(t *testing.T) {
			prefix, suffix, _ := strings.Cut(scope.body, "TH")
			prefix = "<root type=\"DETECTION\">\n<rule id=\"volume\">\n" + prefix + "\n    "
			insideIter := strings.Contains(prefix, "<iterator")
			insideSeq := strings.Contains(prefix, "<sequence")
			path := ""
			if insideIter {
				path = "it."
			}
			raw := func(attrs string, limit int) string {
				return fmt.Sprintf(`%s<threshold id="rate" group_by="%stenant, %suser" range="1m" %s>%d</threshold>
%s</rule></root>`, prefix, path, path, attrs, limit, suffix)
			}
			for _, mode := range []struct {
				name, attrs string
				limit       int
			}{
				{"count", "", 2},
				{"sum", `count_type="SUM" count_field="` + path + `amount"`, 6},
				{"classify", `count_type="CLASSIFY" count_field="` + path + `target"`, 1},
			} {
				for _, local := range []bool{true, false} {
					t.Run(fmt.Sprintf("%s/local=%t", mode.name, local), func(t *testing.T) {
						xml := raw(mode.attrs+fmt.Sprintf(` local_cache="%t"`, local), mode.limit)
						rs, err := verifyAndLoad(t, xml)
						if err != nil {
							t.Fatal(err)
						}
						if insideSeq {
							for _, key := range [][2]string{{"a|b", "c"}, {"a", "b|c"}} {
								if hits := rs.EngineCheck(map[string]any{"tenant": key[0], "user": key[1], "kind": "begin"}); len(hits) != 0 {
									t.Fatal(hits)
								}
							}
						}
						// Both groups reach exactly the limit before the last two events.
						// Duplicate targets do not advance CLASSIFY. Repeated references
						// must not increment any counter twice for one input.
						for i, e := range []struct {
							tenant, user, target string
							want                 int
						}{
							{"a|b", "c", "x", 0}, {"a", "b|c", "x", 0}, {"a|b", "", "y", 0},
							{"a|b", "c", "x", 0}, {"a", "b|c", "x", 0},
							{"a|b", "c", "y", 1}, {"a", "b|c", "y", 1},
						} {
							event := map[string]any{"tenant": e.tenant, "user": e.user, "amount": 3, "target": e.target, "kind": "end"}
							if insideIter {
								event = map[string]any{"items": []any{event}}
							}
							if hits := rs.EngineCheck(event); len(hits) != e.want {
								t.Fatalf("step %d: want %d, got %v", i, e.want, hits)
							}
						}
					})
				}
			}
			for _, tc := range []struct{ name, old, new, reason string }{
				{"empty tuple", path + "tenant, " + path + "user", ", ,", "group_by"},
				{"missing count field", `count_field="amount"`, "", "count_field"},
				{"short range", `range="1m"`, `range="2s"`, "range"},
				{"invalid cache", `local_cache="true"`, `local_cache="1"`, "local_cache"},
				{"zero limit", ">2</threshold>", ">0</threshold>", "threshold"},
			} {
				t.Run(tc.name, func(t *testing.T) {
					valid := raw(`count_type="SUM" count_field="amount" local_cache="true"`, 2)
					xml := prefix + strings.Replace(strings.TrimPrefix(valid, prefix), tc.old, tc.new, 1)
					_, err := verifyAndLoad(t, xml)
					var d ValidationError
					if !errors.As(err, &d) || d.RuleID != "volume" || d.Element != "threshold" || d.Line != strings.Count(prefix, "\n")+1 || d.Column != 5 || !strings.Contains(strings.ToLower(d.Error()), tc.reason) {
						t.Fatalf("expected %q at threshold, got %v", tc.reason, err)
					}
				})
			}
		})
	}
}

// Compare the expression evaluator to independent Go predicates. The same
// declarations can be local or bound from either side of the checklist.
func TestMatrixMixedOperands(t *testing.T) {
	const checks = `
    <check id="trusted" type="PLUGIN">isPrivateIP(ip)</check>
    <check id="owner" type="EQU" field="actor">_$meta.owner</check>
    <check id="override" type="REGEX" field="label"><![CDATA[^urgent-[0-9]+$]]></check>`
	for _, expr := range []struct {
		xml  string
		want func(trusted, owner, override, risky bool) bool
	}{
		{"not (trusted or owner) and (risky or override)", func(a, b, c, d bool) bool { return !a && !b && (c || d) }},
		{"(not trusted and risky) or (owner and not override)", func(a, b, c, d bool) bool { return (!a && d) || (b && !c) }},
		{"(trusted or risky) and (not risky or override) and not owner", func(a, b, c, d bool) bool { return (a || d) && (!d || c) && !b }},
	} {
		for _, iter := range []string{"ANY", "ALL"} {
			nodes := checks + `
    <iterator type="` + iter + `" field="jobs" variable="job">
      <check id="risky" type="MT" field="job.score">_$job.limit</check>
    </iterator>`
			list := `<checklist condition="` + expr.xml + `">`
			for _, scope := range []struct{ name, body string }{
				{"local", list + nodes + "</checklist>"},
				{"before", nodes + list + "</checklist>"},
				{"after", list + "</checklist>" + nodes},
			} {
				for _, root := range []string{"DETECTION", "EXCLUDE"} {
					t.Run(expr.xml+"/"+iter+"/"+scope.name+"/"+root, func(t *testing.T) {
						raw := `<root type="` + root + `"><rule id="audit">` + scope.body + `
  <mask field="secret"/>
</rule></root>`
						rs, err := verifyAndLoad(t, raw)
						if err != nil {
							t.Fatal(err)
						}
						for bits := 0; bits < 32; bits++ {
							a, b, c, x, y := bits&1 != 0, bits&2 != 0, bits&4 != 0, bits&8 != 0, bits&16 != 0
							risky := x || y
							if iter == "ALL" {
								risky = x && y
							}
							want := expr.want(a, b, c, risky) == (root == "DETECTION")
							item := func(v bool) map[string]any {
								return map[string]any{"score": 10, "limit": map[bool]int{true: 9, false: 10}[v]}
							}
							data := map[string]any{
								"ip":    map[bool]string{true: "10.0.0.1", false: "8.8.8.8"}[a],
								"actor": "alice", "meta": map[string]any{"owner": map[bool]string{true: "alice", false: "bob"}[b]},
								"label": map[bool]string{true: "urgent-7", false: "urgent-x"}[c],
								"jobs":  []any{item(x), item(y)}, "secret": "original",
							}
							out := rs.EngineCheck(data)
							if len(out) > 1 || (len(out) == 1) != want || (want && out[0]["secret"] != defaultMaskReplacement) || data["secret"] != "original" {
								t.Fatalf("inputs %05b, want forwarded=%t with masked copy, got %v, input=%v", bits, want, out, data)
							}
						}
						invalid := strings.Replace(raw, expr.xml, strings.ReplaceAll(expr.xml, "risky", "missing"), 1)
						_, err = verifyAndLoad(t, invalid)
						if !errors.Is(err, ErrUnknownConditionReference) || !strings.Contains(err.Error(), "missing") {
							t.Fatalf("expected unknown condition reference, got %v", err)
						}
					})
				}
			}
		}
	}
}

func TestMatrixSequenceAttributes(t *testing.T) {
	const raw = `<root type="DETECTION"><rule id="join">
  <sequence within="1m" local_cache="true">
    <event id="start" group_by="tenant,src"><check type="EQU" field="kind">send</check></event>
    <event id="end" group_by="tenant,dst"><check type="EQU" field="kind">receive</check></event>
    <condition>start -> end</condition>
  </sequence>
</rule></root>`
	for _, tc := range []struct {
		old, new, element, reason string
		line                      int
	}{
		{`local_cache="true"`, `local_cache="1"`, "sequence", "local_cache", 2},
		{`local_cache="true"`, `group_by=", ,"`, "sequence", "group_by", 2},
		{"tenant,src", ", ,", "event", "group_by", 3},
		{"tenant,dst", "dst", "event", "group_by", 4},
		{"start -> end", "start -> absent", "condition", "absent", 5},
	} {
		t.Run(tc.new, func(t *testing.T) {
			_, err := verifyAndLoad(t, strings.Replace(raw, tc.old, tc.new, 1))
			var d ValidationError
			if !errors.As(err, &d) || d.Element != tc.element || d.RuleID != "join" || d.Line != tc.line || !strings.Contains(d.Message, tc.reason) {
				t.Fatalf("expected %q on line %d, got %v", tc.reason, tc.line, err)
			}
		})
	}
}

// When the second event has no independent kind check, its missing input
// must not divert the first event to the wrong state key.
func TestMatrixSequenceContextMissingField(t *testing.T) {
	for _, body := range []string{
		`<check type="EQU" field="received">_@file</check>`,
		`<checklist><check type="EQU" field="received">_@file</check></checklist>`,
		`<checklist condition="ok"><check id="ok" type="EQU" field="received">_@file</check></checklist>`,
	} {
		t.Run(body, func(t *testing.T) {
			raw := `<root type="DETECTION"><rule id="copy">
  <sequence within="1m" local_cache="true">
    <event id="end" group_by="dst">` + body + `</event>
    <event id="start" group_by="src">
      <check type="NOTNULL" field="sent"/>
      <append field="_@file">_$sent</append>
    </event>
    <condition>start -> end</condition>
  </sequence>
</rule></root>`
			rs, err := verifyAndLoad(t, raw)
			if err != nil {
				t.Fatal(err)
			}
			for i, e := range []map[string]any{
				{"src": "alice", "dst": "outside", "sent": "file"},
				{"src": "outside", "dst": "alice", "received": "file"},
			} {
				if got := len(rs.EngineCheck(e)); got != i {
					t.Fatalf("step %d: got %d hits", i, got)
				}
			}
		})
	}
}

// One input can satisfy the static checks of two OR branches. The branch
// without its own complete key must not consume a threshold observation.
func TestMatrixSequenceBranchCounter(t *testing.T) {
	const raw = `<root type="DETECTION"><rule id="session">
  <sequence within="1m" local_cache="true">
    <event id="login" group_by="src"><check type="EQU" field="kind">login</check></event>
    <event id="transfer" group_by="dst">
      <check type="EQU" field="kind" logic="OR" delimiter="|">transfer|both</check>
      <checklist condition="rate"><threshold id="rate" group_by="actor" range="1m" local_cache="true">1</threshold></checklist>
    </event>
    <event id="logout" group_by="src"><check type="EQU" field="kind">both</check></event>
    <condition>login -> (transfer or logout)</condition>
  </sequence>
</rule></root>`
	for _, dst := range []string{"", "alice"} {
		t.Run("destination="+dst, func(t *testing.T) {
			rs, err := verifyAndLoad(t, raw)
			if err != nil {
				t.Fatal(err)
			}
			// A complete key allows both branches to run, even if only logout
			// completes the first sequence. Only that case has a prior count.
			want := []int{0, 1, 0, 0, 1}
			if dst != "" {
				want = []int{0, 1, 0, 1, 0}
			}
			for i, event := range []map[string]any{
				{"kind": "login", "src": "alice"},
				{"kind": "both", "src": "alice", "dst": dst, "actor": "account"},
				{"kind": "login", "src": "alice"},
				{"kind": "transfer", "dst": "alice", "actor": "account"},
				{"kind": "transfer", "dst": "alice", "actor": "account"},
			} {
				if got := len(rs.EngineCheck(event)); got != want[i] {
					t.Fatalf("step %d, got %d hits, want %d", i, got, want[i])
				}
			}
		})
	}
}
