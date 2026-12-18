package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"AgentSmith-HUB/project"
	"AgentSmith-HUB/rules_engine"
	"github.com/labstack/echo/v4"
)

func TestRulesetEditorCommitAndInstallParity(t *testing.T) {
	const id = "validation_parity"
	setupLocalRulesetTest(t, id, "actual")
	raw, err := os.ReadFile("../rules_engine/testdata/parity/legacy.xml")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		old, new string
		valid    bool
	}{
		{"", "", true},
		{"container_privileged or", "typo or", false},
		{"60s", "1s", false},
		{"create|update", "create", false},
	} {
		content := strings.Replace(string(raw), tc.old, tc.new, 1)
		result := requestVerification(t, "rulesets", id, content)
		if result.Valid != tc.valid || (len(result.Errors) == 0) != tc.valid {
			t.Fatalf("verify %q: %+v", tc.new, result)
		}
		if err := verifyPendingChangeContent("ruleset", id, content); (err == nil) != tc.valid {
			t.Fatalf("commit %q: %v", tc.new, err)
		}
		before, _ := project.GetRuleset(id)
		_, err := installRuleset(t.Context(), &ComponentReloadRequest{ID: id, Type: "ruleset", NewContent: content}, false)
		after, _ := project.GetRuleset(id)
		if (err == nil) != tc.valid || !tc.valid && before != after {
			t.Fatalf("install %q: %v", tc.new, err)
		}
	}
}

func TestVerifyResponseDetails(t *testing.T) {
	for _, tc := range []struct {
		kind, raw string
		line, col int
		phrases   []string
	}{
		{"rulesets", `<root>
 <rule id="demo">
  <checklist>
    <check type="PLUGIN">cidrMatch(ip)</check>
    <check type="EQU">x</check>
  </checklist>
 </rule>
</root>`, 4, 5, []string{"demo", "checklist", "cidrMatch", "cidr", "line 5", "field cannot be empty"}},
		{"skills", "description: test\ncontent: [not-a-string]", 2, 0, []string{"cannot unmarshal"}},
		{"rulesets", "", 0, 0, []string{"configuration is empty"}},
	} {
		result := requestVerification(t, tc.kind, "demo", tc.raw)
		if result.Valid || len(result.Errors) == 0 {
			t.Fatalf("response: %+v", result)
		}
		first := result.Errors[0]
		if first.Line != tc.line || first.Column != tc.col || first.Stage == "" || first.Message == "" {
			t.Errorf("invalid location: %+v", result)
		}
		for _, phrase := range tc.phrases {
			if !strings.Contains(result.Error, phrase) {
				t.Errorf("missing %q: %+v", phrase, result)
			}
		}
	}
}

type verifyResponse struct {
	Valid    bool
	Error    string
	Errors   []rules_engine.ValidationError
	Warnings []rules_engine.ValidationWarning
}

func requestVerification(t *testing.T, kind, id, raw string) verifyResponse {
	t.Helper()
	body, err := json.Marshal(map[string]string{"raw": raw})
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/", bytes.NewReader(body))
	req.Header.Set(echo.HeaderContentType, echo.MIMEApplicationJSON)
	rec := httptest.NewRecorder()
	c := echo.New().NewContext(req, rec)
	c.SetParamNames("type", "id")
	c.SetParamValues(kind, id)
	if err := verifyComponent(c); err != nil {
		t.Fatal(err)
	}
	var result verifyResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &result); err != nil || rec.Code != http.StatusOK {
		t.Fatalf("verify returned %d: %s", rec.Code, rec.Body)
	}
	return result
}

func TestVerifyEngineFixtures(t *testing.T) {
	for _, tc := range []struct{ file, original, invalid, rule, element string }{
		{"parity/legacy", "container_privileged or", "unknown or", "ID-003", "checklist"},
		{"rulesets/cep_event_time_window", `within="30s"`, `within="1s"`, "window", "sequence"},
		{"rulesets/cep_login_access", "login -> access", "login -> missing", "r1", "condition"},
		{"rulesets/full_coverage_cep", `field="event_type">exploit`, ">exploit", "c01_multi", "check"},
		{"rulesets/full_coverage", `range="3600s"`, `range="oops"`, "r09_th_cnt", "threshold"},
		{"rulesets/full_coverage", `hashMD5("ev-bench-001")`, "hashMD5()", "r14_plug_mod", "modify"},
		{"rulesets/full_coverage_exclude", `type="START"`, `type="UNKNOWN"`, "ex2", "check"},
		{"rulesets/tps_composite", "^/api/v[0-9]+/", "[", "r1", "check"},
	} {
		t.Run(tc.file+"/"+tc.rule, func(t *testing.T) {
			raw, err := os.ReadFile("../rules_engine/testdata/" + tc.file + ".xml")
			if err != nil {
				t.Fatal(err)
			}
			before, after, ok := strings.Cut(string(raw), tc.original)
			if !ok {
				t.Fatalf("fixture missing %q", tc.original)
			}
			good := requestVerification(t, "rulesets", "fixture", string(raw))
			if !good.Valid || len(good.Errors) != 0 || good.Error != "" {
				t.Fatalf("valid fixture rejected: %+v", good)
			}
			if err := verifyPendingChangeContent("ruleset", "fixture", string(raw)); err != nil {
				t.Fatal(err)
			}
			changed := before + tc.invalid + after
			bad := requestVerification(t, "rulesets", "fixture", changed)
			if bad.Valid || len(bad.Errors) == 0 {
				t.Fatalf("invalid fixture accepted: %+v", bad)
			}
			first := bad.Errors[0]
			if first.RuleID != tc.rule || first.Element != tc.element || first.Line != 1+strings.Count(before, "\n") || first.Column < 1 || first.Path == "" || first.Stage == "" || !strings.Contains(bad.Error, first.Error()) {
				t.Fatalf("incorrect diagnostic: %+v", bad)
			}
			if err := verifyPendingChangeContent("ruleset", "fixture", changed); err == nil || err.Error() != bad.Error {
				t.Fatalf("commit: %v, editor: %s", err, bad.Error)
			}
		})
	}
}

func TestVerifyWarningDoesNotBlockCommit(t *testing.T) {
	const raw = `<root><rule id="counter">
  <threshold range="1m" group_by="actor" count_field="unused" local_cache="true">2</threshold>
</rule></root>`
	result := requestVerification(t, "rulesets", "fixture", raw)
	if !result.Valid || len(result.Errors) != 0 || result.Error != "" || len(result.Warnings) != 1 {
		t.Fatalf("expected one advisory: %+v", result)
	}
	if w := result.Warnings[0]; w.RuleID != "counter" || w.Line != 2 || w.Column != 3 || w.Element != "threshold" {
		t.Fatalf("misplaced advisory: %+v", w)
	}
	if err := verifyPendingChangeContent("ruleset", "fixture", raw); err != nil {
		t.Fatal(err)
	}
}
