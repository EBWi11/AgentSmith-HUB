package api

import (
	"AgentSmith-HUB/common"
	"AgentSmith-HUB/local_plugin/add_rule"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"time"

	"github.com/labstack/echo/v4"
)

const (
	ruleWriterKey  = "cluster:leader:rule_writer"
	ruleWriterPath = "/internal/ruleset-rule"
)

// Rotates on leader restart. This credential is never accepted by management
// routes. Publish address and key together so followers cannot mix generations.
var ruleWriterToken = rand.Text()

type ruleEndpoint struct {
	Address string `json:"address"`
	Token   string `json:"token"`
}

func publishRuleEndpoint(ctx context.Context, ip string) error {
	port := "8080"
	if common.Config != nil && common.Config.APIPort != "" {
		port = common.Config.APIPort
	}
	endpoint := ruleEndpoint{net.JoinHostPort(ip, port), ruleWriterToken}
	data, err := json.Marshal(endpoint)
	if err != nil {
		return err
	}
	return common.GetRedisClient().MSet(ctx, common.LeaderNodeIDRedisKey, ip, ruleWriterKey, data).Err()
}

func receiveRule(c echo.Context) error {
	if subtle.ConstantTimeCompare([]byte(c.Request().Header.Get("token")), []byte(ruleWriterToken)) != 1 {
		return unauthorizedError(c, "Invalid rule writer credential")
	}
	var req add_rule.Request
	if err := json.NewDecoder(c.Request().Body).Decode(&req); err != nil {
		return c.JSON(http.StatusBadRequest, map[string]string{"error": "invalid rule request"})
	}
	result, err := writeRule(c.Request().Context(), req)
	if err != nil {
		return c.JSON(http.StatusConflict, map[string]string{"error": err.Error()})
	}
	return c.JSON(http.StatusOK, result)
}

var ruleClient = &http.Client{
	Timeout:       30 * time.Second,
	Transport:     &http.Transport{IdleConnTimeout: time.Minute},
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

func forwardRule(ctx context.Context, req add_rule.Request) (add_rule.Result, error) {
	var result add_rule.Result
	client := common.GetRedisClient()
	if client == nil {
		return result, errors.New("leader discovery unavailable")
	}
	values, err := client.MGet(ctx, common.LeaderNodeIDRedisKey, ruleWriterKey).Result()
	if err != nil {
		return result, fmt.Errorf("discover rule writer: %w", err)
	}
	var endpoint ruleEndpoint
	raw, _ := values[1].(string)
	if json.Unmarshal([]byte(raw), &endpoint) != nil || endpoint.Token == "" {
		return result, errors.New("leader rule writer unavailable; check leader version and startup")
	}
	host, port, err := net.SplitHostPort(endpoint.Address)
	n, portErr := strconv.ParseUint(port, 10, 16)
	if err != nil || portErr != nil || n == 0 || net.ParseIP(host) == nil || host != values[0] {
		return result, errors.New("invalid or stale leader rule writer address")
	}
	data, err := json.Marshal(req)
	if err != nil {
		return result, err
	}
	r, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://"+endpoint.Address+ruleWriterPath, bytes.NewReader(data))
	if err != nil {
		return result, err
	}
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("token", endpoint.Token)
	resp, err := ruleClient.Do(r)
	if err != nil {
		return result, fmt.Errorf("leader rule request failed; outcome unknown: %w", err)
	}
	defer resp.Body.Close()
	var reply struct {
		add_rule.Result
		Error string `json:"error"`
	}
	rawReply, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil || json.Unmarshal(rawReply, &reply) != nil {
		return result, errors.New("invalid response from leader; outcome unknown")
	}
	if reply.Error != "" {
		return result, errors.New(reply.Error)
	}
	if resp.StatusCode != http.StatusOK || reply.RuleID == "" {
		return result, fmt.Errorf("unexpected leader response (HTTP %d)", resp.StatusCode)
	}
	return reply.Result, nil
}
