package api

import (
	"encoding/json"
	"io"
	"net"
	"net/http"

	"AgentSmith-HUB/upgrade"
	"github.com/labstack/echo/v4"
)

// Binding must succeed before the watchdog or the leader sees this node as ready.
func serveHub(e *echo.Echo, address string) error {
	l, err := net.Listen("tcp", address)
	if err != nil {
		return err
	}
	e.Listener = l
	if upgrade.Default != nil {
		upgrade.Default.Ready()
	}
	return e.Start(address)
}

func upgradeStatus(c echo.Context) error {
	if upgrade.Default == nil {
		return echo.NewHTTPError(503, "Upgrade manager unavailable")
	}
	status, err := upgrade.Default.Status(c.Request().Context(), c.QueryParam("refresh") == "1")
	if err != nil {
		return echo.NewHTTPError(503, "Upgrade state unavailable")
	}
	c.Response().Header().Set("Cache-Control", "no-store")
	return c.JSON(http.StatusOK, status)
}

func upgradeChanges(c echo.Context) error {
	if upgrade.Default == nil {
		return echo.NewHTTPError(503, "Upgrade manager unavailable")
	}
	scope := c.QueryParam("scope")
	if scope != "" && scope != "cluster" {
		return echo.NewHTTPError(400, "Only whole-cluster upgrades are supported")
	}
	changes, err := upgrade.Default.Changes(c.Request().Context())
	if err != nil {
		return echo.NewHTTPError(503, "Release changes unavailable")
	}
	c.Response().Header().Set("Cache-Control", "no-store")
	return c.JSON(http.StatusOK, changes)
}

// Upgrades always cover the whole cluster. A leader-only or per-node scope is
// rejected instead of silently widening or narrowing the rollout.
func startUpgrade(c echo.Context) error {
	if upgrade.Default == nil {
		return echo.NewHTTPError(503, "Upgrade manager unavailable")
	}
	var req struct {
		Target string   `json:"target"`
		Scope  string   `json:"scope"`
		Nodes  []string `json:"nodes"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(c.Response(), c.Request().Body, 64<<10))
	dec.DisallowUnknownFields()
	if dec.Decode(&req) != nil || dec.Decode(new(any)) != io.EOF {
		return echo.NewHTTPError(400, "Invalid upgrade request")
	}
	if req.Scope == "" {
		req.Scope = "cluster"
	}
	if req.Scope != "cluster" {
		return echo.NewHTTPError(400, "Only whole-cluster upgrades are supported")
	}
	j, err := upgrade.Default.Start(c.Request().Context(), req.Target, req.Scope, req.Nodes)
	if err != nil {
		return echo.NewHTTPError(409, err.Error())
	}
	return c.JSON(http.StatusAccepted, j)
}
