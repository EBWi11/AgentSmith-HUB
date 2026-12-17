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
		body, _ := json.Marshal(map[string]string{"raw": content})
		req := httptest.NewRequest(http.MethodPost, "/", bytes.NewReader(body))
		req.Header.Set(echo.HeaderContentType, echo.MIMEApplicationJSON)
		rec := httptest.NewRecorder()
		c := echo.New().NewContext(req, rec)
		c.SetParamNames("type", "id")
		c.SetParamValues("rulesets", id)
		if err := verifyComponent(c); err != nil {
			t.Fatal(err)
		}
		var result struct {
			Valid  bool
			Errors []json.RawMessage
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &result); err != nil || rec.Code != 200 || result.Valid != tc.valid || (len(result.Errors) == 0) != tc.valid {
			t.Fatalf("verify %q: %s", tc.new, rec.Body.String())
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
