package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"AgentSmith-HUB/upgrade"
	"github.com/labstack/echo/v4"
)

func TestUpgradeManagementBoundary(t *testing.T) {
	setupWriter(t)
	old := upgrade.Default
	t.Cleanup(func() { upgrade.Default = old })
	upgrade.Default = &upgrade.Manager{}
	e := echo.New()
	auth := e.Group("", buildAuthMiddleware("local-test"))
	registerSharedReadRoutes(auth)
	auth.POST("/upgrade", startUpgrade)
	for _, tc := range []struct {
		token string
		want  int
	}{{"", http.StatusUnauthorized}, {"local-test", http.StatusBadRequest}} {
		req := httptest.NewRequest("GET", "/upgrade/changes?scope=other", nil)
		req.Header.Set("token", tc.token)
		rec := httptest.NewRecorder()
		e.ServeHTTP(rec, req)
		if rec.Code != tc.want {
			t.Errorf("upgrade changes got %d want %d", rec.Code, tc.want)
		}
	}
	for _, c := range []struct {
		method, body, token string
		want                int
	}{
		{"GET", "", "", http.StatusUnauthorized},
		{"POST", "{}", "", http.StatusUnauthorized},
		{"POST", `{"target":"v1.0.0","scope":"leader","url":"file:///example"}`, "local-test", http.StatusBadRequest},
		{"POST", `{}{}`, "local-test", http.StatusBadRequest},
		{"POST", `{"target":"v1.0.0","scope":"leader","nodes":["L"]}`, "local-test", http.StatusBadRequest},
		{"POST", `{"target":"v1.0.0","scope":"cluster","nodes":["L"]}`, "local-test", http.StatusConflict},
	} {
		req := httptest.NewRequest(c.method, "/upgrade", strings.NewReader(c.body))
		req.Header.Set("token", c.token)
		rec := httptest.NewRecorder()
		e.ServeHTTP(rec, req)
		if rec.Code != c.want {
			t.Errorf("%s %s got %d want %d", c.method, c.body, rec.Code, c.want)
		}
	}
}
