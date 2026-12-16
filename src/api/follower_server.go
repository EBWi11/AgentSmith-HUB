package api

import (
	"AgentSmith-HUB/common"
	"AgentSmith-HUB/logger"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/labstack/echo/v4"
	"github.com/labstack/echo/v4/middleware"
)

var followerToken string // Store token read at startup

const (
	followerTokenReadMaxAttempts = 30
	followerTokenRetryInterval   = time.Second
)

var readFollowerToken = ReadTokenFromRedis
var sleepBeforeFollowerTokenRetry = time.Sleep

func waitForFollowerToken(maxAttempts int, retryInterval time.Duration) (string, error) {
	var lastErr error

	for attempt := 1; attempt <= maxAttempts; attempt++ {
		token, err := readFollowerToken()
		if err == nil && token != "" {
			return token, nil
		}

		if err != nil {
			lastErr = err
		} else {
			lastErr = errors.New("empty token returned from Redis")
		}

		if attempt == maxAttempts {
			break
		}

		logger.Info("Follower token not available yet, retrying",
			"attempt", attempt,
			"max_attempts", maxAttempts,
			"retry_interval", retryInterval.String(),
			"error", lastErr)
		sleepBeforeFollowerTokenRetry(retryInterval)
	}

	return "", fmt.Errorf("failed to read follower token from Redis after %d attempts: %w", maxAttempts, lastErr)
}

// ServerStartFollower starts the follower API server with read-only endpoints
func ServerStartFollower(listenAddr string) error {
	if common.IsCurrentNodeLeader() {
		logger.Info("Leader node: skipping follower server startup")
		return nil
	}

	var err error
	followerToken, err = waitForFollowerToken(followerTokenReadMaxAttempts, followerTokenRetryInterval)
	if err != nil {
		logger.Error("Failed to read token from Redis, follower server will not start",
			"attempts", followerTokenReadMaxAttempts,
			"error", err)
		return err
	}

	e := echo.New()
	e.HideBanner = true

	// Add CORS middleware
	e.Use(middleware.CORSWithConfig(middleware.CORSConfig{
		AllowOrigins: []string{"*"},
		AllowMethods: []string{http.MethodGet, http.MethodHead, http.MethodOptions},
		AllowHeaders: []string{echo.HeaderOrigin, echo.HeaderContentType, echo.HeaderAccept, echo.HeaderAuthorization, "token", "Authorization"},
	}))

	// Add request logging
	e.Use(middleware.LoggerWithConfig(middleware.LoggerConfig{
		Format: "follower-api ${time_rfc3339} ${method} ${uri} ${status} ${latency_human}\n",
	}))

	// Recovery middleware
	e.Use(middleware.Recover())

	// Public endpoints (no authentication required)
	e.GET("/ping", func(c echo.Context) error {
		return c.JSON(http.StatusOK, map[string]string{
			"message": "pong",
			"role":    "follower",
		})
	})

	registerSharedPublicRoutes(e)

	e.GET("/follower-status", func(c echo.Context) error {
		return c.JSON(http.StatusOK, map[string]interface{}{
			"role":    "follower",
			"address": listenAddr,
			"leader":  common.Config.Leader,
		})
	})

	// Protected endpoints (require authentication)
	auth := e.Group("", buildAuthMiddleware(followerToken))
	registerSharedReadRoutes(auth)

	// Block all write operations with helpful error messages
	blockWriteOperation := func(c echo.Context) error {
		return c.JSON(http.StatusForbidden, map[string]interface{}{
			"error":   "Write operations not allowed on follower node",
			"message": "Please use the leader node for write operations",
			"leader":  common.Config.Leader,
		})
	}

	// Block all POST, PUT, DELETE operations
	e.POST("/*", blockWriteOperation)
	e.PUT("/*", blockWriteOperation)
	e.DELETE("/*", blockWriteOperation)
	e.PATCH("/*", blockWriteOperation)

	logger.Info("Starting follower API server", "addr", listenAddr)

	if err := serveHub(e, listenAddr); err != nil && !errors.Is(err, http.ErrServerClosed) {
		logger.Error("Follower API server failed to start", "error", err)
		return err
	}
	return nil
}
