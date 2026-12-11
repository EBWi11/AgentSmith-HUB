package api

import (
	"AgentSmith-HUB/common"
	"AgentSmith-HUB/logger"
	"AgentSmith-HUB/project"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/labstack/echo/v4"
)

// ErrorLogEntry represents a single error log entry
type ErrorLogEntry struct {
	Timestamp   time.Time              `json:"timestamp"`
	Level       string                 `json:"level"`
	Message     string                 `json:"message"`
	Source      string                 `json:"source"`       // "hub" or "plugin"
	NodeID      string                 `json:"node_id"`      // cluster node identifier
	NodeAddress string                 `json:"node_address"` // cluster node address
	Context     string                 `json:"context"`      // additional context from log
	Error       string                 `json:"error"`        // error details
	Line        int                    `json:"line"`         // line number in log source
	File        string                 `json:"file,omitempty"`
	Function    string                 `json:"function,omitempty"`
	Details     map[string]interface{} `json:"details,omitempty"`
}

// ErrorLogResponse represents the response for error log queries
type ErrorLogResponse struct {
	Logs       []ErrorLogEntry `json:"logs"`
	TotalCount int             `json:"total_count"`
	HasMore    bool            `json:"has_more"`
}

// ClusterErrorLogResponse represents aggregated error logs from cluster
type ClusterErrorLogResponse struct {
	Logs       []ErrorLogEntry     `json:"logs"`
	NodeStats  map[string]NodeStat `json:"node_stats"`
	TotalCount int                 `json:"total_count"`
}

// AgentLogAPIEntry represents one agent log entry for the frontend.
type AgentLogAPIEntry struct {
	common.AgentLogEntry
	Comments []common.AgentLogComment `json:"comments,omitempty"`
}

type AgentLogAPIResponse struct {
	Logs       []AgentLogAPIEntry `json:"logs"`
	TotalCount int                `json:"total_count"`
	HasMore    bool               `json:"has_more"`
}

// AgentLogCommentRequest is the payload for creating a new comment.
type AgentLogCommentRequest struct {
	Comment string `json:"comment"`
	Tag     string `json:"tag,omitempty"`
}

// NodeStat represents error statistics for a node
type NodeStat struct {
	NodeID       string `json:"node_id"`
	HubErrors    int    `json:"hub_errors"`
	PluginErrors int    `json:"plugin_errors"`
	TotalErrors  int    `json:"total_errors"`
}

func parseRFC3339Time(raw string) (time.Time, bool) {
	if raw == "" {
		return time.Time{}, false
	}
	if t, err := time.Parse(time.RFC3339Nano, raw); err == nil {
		return t, true
	}
	if t, err := time.Parse(time.RFC3339, raw); err == nil {
		return t, true
	}
	return time.Time{}, false
}

// getUnifiedErrorLogs gets retained structured logs from Redis.
func getUnifiedErrorLogs(filter common.ErrorLogFilter) ([]ErrorLogEntry, int, error) {
	var projectsBySequence map[string][]string
	if filter.Project != "" {
		projectsBySequence = logProjectsBySequence()
	}
	logs, totalCount, err := common.GetErrorLogsFromRedisWithFilter(filter, projectsBySequence)
	if err != nil {
		return nil, 0, fmt.Errorf("failed to get error logs from Redis: %w", err)
	}

	// Convert common.ErrorLogEntry to api.ErrorLogEntry
	apiLogs := make([]ErrorLogEntry, 0, len(logs))
	for _, log := range logs {
		apiLog := ErrorLogEntry{
			Timestamp:   log.Timestamp,
			Level:       log.Level,
			Message:     log.Message,
			Source:      log.Source,
			NodeID:      log.NodeID,
			NodeAddress: log.NodeID, // Use NodeID as address for now
			Error:       log.Error,  // Include error details
			Line:        log.Line,
			File:        log.File,
			Function:    log.Function,
			Details:     log.Details,
		}

		// Build context JSON from details; include error message so Raw Context shows it
		contextObj := make(map[string]interface{})
		for k, v := range log.Details {
			contextObj[k] = v
		}
		if log.Error != "" {
			contextObj["error"] = log.Error
		}
		if len(contextObj) > 0 {
			if contextBytes, err := json.Marshal(contextObj); err == nil {
				apiLog.Context = string(contextBytes)
			}
		}

		apiLogs = append(apiLogs, apiLog)
	}

	return apiLogs, totalCount, nil
}

// getErrorLogs handles GET /error-logs - unified endpoint for all nodes
func getErrorLogs(c echo.Context) error {
	var filter common.ErrorLogFilter

	// Parse query parameters
	filter.Source = c.QueryParam("source")
	filter.NodeID = c.QueryParam("node_id")
	filter.Keyword = c.QueryParam("keyword")
	filter.Plugin = c.QueryParam("plugin")
	filter.RunID = c.QueryParam("run_id")
	filter.Project = c.QueryParam("project")
	filter.Level = strings.ToLower(strings.TrimSpace(c.QueryParam("level")))

	// Parse time filters
	if startTime := c.QueryParam("start_time"); startTime != "" {
		if parsed, ok := parseRFC3339Time(startTime); ok {
			filter.StartTime = parsed
		}
	}
	if endTime := c.QueryParam("end_time"); endTime != "" {
		if parsed, ok := parseRFC3339Time(endTime); ok {
			filter.EndTime = parsed
		}
	}

	if filter.StartTime.IsZero() && filter.EndTime.IsZero() {
		if date := c.QueryParam("date"); date != "" {
			start, end, err := logDayRange(date)
			if err != nil {
				return c.JSON(http.StatusBadRequest, map[string]string{"error": "date must use YYYY-MM-DD format"})
			}
			filter.StartTime, filter.EndTime = start, end
		}
	}

	filter.Limit, filter.Offset = logPagination(c)

	// All nodes can access unified logs from Redis
	logs, totalCount, err := getUnifiedErrorLogs(filter)
	if err != nil {
		logger.Error("Failed to get unified error logs", "error", err)
		return c.JSON(http.StatusInternalServerError, map[string]string{
			"error": "Failed to read error logs: " + err.Error(),
		})
	}

	response := ErrorLogResponse{
		Logs:       logs,
		TotalCount: totalCount,
		HasMore:    filter.Limit < totalCount-filter.Offset,
	}

	return c.JSON(http.StatusOK, response)
}

// Use the server's calendar day, as the plugin statistics do.
func logDayRange(date string) (start, end time.Time, err error) {
	now := time.Now()
	if date == "" || date == "today" {
		date = now.Format(time.DateOnly)
	}
	start, err = time.ParseInLocation(time.DateOnly, date, now.Location())
	return start, start.AddDate(0, 0, 1).Add(-time.Nanosecond), err
}

func logProjectsBySequence() map[string][]string {
	projectsBySequence := make(map[string][]string)
	project.ForEachProject(func(id string, p *project.Project) bool {
		if p == nil || p.Testing {
			return true
		}
		sequences := make(map[string]struct{})
		for _, node := range p.BackUpFlowNodes {
			sequences[node.FromPNS] = struct{}{}
			sequences[node.ToPNS] = struct{}{}
		}
		delete(sequences, "")
		for sequence := range sequences {
			projectsBySequence[sequence] = append(projectsBySequence[sequence], id)
		}
		return true
	})
	return projectsBySequence
}

func getErrorLogSummary(c echo.Context) error {
	start, end, err := logDayRange(c.QueryParam("date"))
	if err != nil {
		return c.JSON(http.StatusBadRequest, map[string]string{"error": "date must use YYYY-MM-DD format"})
	}
	summary, err := common.SummarizeErrorLogs(c.QueryParam("node_id"), start, end, logProjectsBySequence())
	if err != nil {
		return c.JSON(http.StatusInternalServerError, map[string]string{"error": "Failed to summarize error logs"})
	}
	return c.JSON(http.StatusOK, struct {
		Date string `json:"date"`
		common.ErrorLogSummary
	}{start.Format(time.DateOnly), summary})
}

func logPagination(c echo.Context) (limit, offset int) {
	limit, _ = strconv.Atoi(c.QueryParam("limit"))
	if limit <= 0 {
		limit = 100
	}
	offset, _ = strconv.Atoi(c.QueryParam("offset"))
	return min(limit, 500), max(offset, 0)
}

// getAgentLogs returns retained runs filtered before pagination.
func getAgentLogs(c echo.Context) error {
	if common.GetRedisClient() == nil {
		return c.JSON(http.StatusServiceUnavailable, map[string]string{"error": "Agent logs are unavailable"})
	}
	agentID := strings.TrimSpace(c.QueryParam("agent"))
	project := strings.TrimSpace(c.QueryParam("project"))
	nodeID := c.QueryParam("node_id")
	runID := c.QueryParam("id")
	status := c.QueryParam("status")
	keyword := strings.ToLower(strings.TrimSpace(c.QueryParam("keyword")))
	startTime, _ := parseRFC3339Time(c.QueryParam("start_time"))
	endTime, _ := parseRFC3339Time(c.QueryParam("end_time"))
	limit, offset := logPagination(c)

	const prefix = "hub:agent_logs:"
	keys := []string{prefix + agentID}
	if agentID == "" {
		var err error
		keys, err = common.RedisKeys(prefix + "*")
		if err != nil {
			return c.JSON(http.StatusInternalServerError, map[string]string{"error": "Failed to list agent logs"})
		}
		slices.Sort(keys)
		keys = slices.Compact(keys)
	}

	matches := make([]common.AgentLogEntry, 0)
	for _, key := range keys {
		entries, err := common.RedisLRange(key, 0, common.AgentLogMaxEntries-1)
		if err != nil {
			return c.JSON(http.StatusInternalServerError, map[string]string{"error": "Failed to read agent logs"})
		}
		for _, raw := range entries {
			var entry common.AgentLogEntry
			if err := json.Unmarshal([]byte(raw), &entry); err != nil {
				continue
			}
			if entry.AgentID == "" {
				entry.AgentID = strings.TrimPrefix(key, prefix)
			}
			if nodeID != "" && nodeID != "all" && entry.NodeID != nodeID || runID != "" && entry.ID != runID {
				continue
			}
			if !startTime.IsZero() && entry.Timestamp.Before(startTime) ||
				!endTime.IsZero() && entry.Timestamp.After(endTime) {
				continue
			}
			if project != "" && !strings.Contains(entry.ProjectID, project) && !strings.Contains(entry.ProjectNodeSequence, project) {
				continue
			}
			if status == "failed" && entry.Error == "" || status == "completed" && entry.Error != "" {
				continue
			}
			if keyword != "" && !agentLogMatches(entry, keyword) {
				continue
			}
			matches = append(matches, entry)
		}
	}

	sort.SliceStable(matches, func(i, j int) bool {
		return matches[i].Timestamp.After(matches[j].Timestamp)
	})
	total := len(matches)
	resp := AgentLogAPIResponse{Logs: []AgentLogAPIEntry{}, TotalCount: total, HasMore: limit < total-offset}
	if offset < total {
		for _, entry := range matches[offset : offset+min(limit, total-offset)] {
			comments, _ := common.GetAgentLogComments(entry.ID, 100)
			resp.Logs = append(resp.Logs, AgentLogAPIEntry{AgentLogEntry: entry, Comments: comments})
		}
	}
	return c.JSON(http.StatusOK, resp)
}

func agentLogMatches(entry common.AgentLogEntry, keyword string) bool {
	for _, value := range []string{
		entry.ID, entry.AgentID, entry.ProjectID, entry.ProjectNodeSequence, entry.NodeID,
		entry.Error, entry.RawInput, entry.RawOutput, entry.Trace,
	} {
		if strings.Contains(strings.ToLower(value), keyword) {
			return true
		}
	}
	return false
}

// postAgentLogComment handles POST /agent-logs/:agentId/:logId/comments.
func postAgentLogComment(c echo.Context) error {
	agentID := c.Param("agentId")
	logID := c.Param("logId")
	if logID == "" || agentID == "" {
		return c.JSON(http.StatusBadRequest, map[string]string{
			"error": "agentId and logId are required",
		})
	}

	var req AgentLogCommentRequest
	if err := c.Bind(&req); err != nil || strings.TrimSpace(req.Comment) == "" {
		return c.JSON(http.StatusBadRequest, map[string]string{
			"error": "comment is required",
		})
	}

	found, err := common.FindAgentLogByID(agentID, logID)
	if err != nil {
		return c.JSON(http.StatusInternalServerError, map[string]string{
			"error": "Failed to validate log ownership: " + err.Error(),
		})
	}
	if found == nil {
		return c.JSON(http.StatusBadRequest, map[string]string{
			"error": "log_id does not belong to this agent",
		})
	}

	locked, err := common.AgentLogMemoryCommitted(logID)
	if err != nil {
		return c.JSON(http.StatusInternalServerError, map[string]string{
			"error": "Failed to check log comment lock: " + err.Error(),
		})
	}
	if locked {
		return c.JSON(http.StatusConflict, map[string]string{
			"error": "memory has already been applied for this log; further comments are not allowed",
		})
	}

	author := c.Request().Header.Get("X-User")
	if author == "" {
		author = "anonymous"
	}

	entry := common.AgentLogComment{
		Type:      "user_comment",
		Author:    author,
		Comment:   strings.TrimSpace(req.Comment),
		Tag:       strings.TrimSpace(req.Tag),
		CreatedAt: time.Now(),
	}

	if err := common.AppendAgentLogComment(logID, entry); err != nil {
		logger.Error("Failed to append agent log comment", "error", err, "log_id", logID)
		return c.JSON(http.StatusInternalServerError, map[string]string{
			"error": "Failed to write comment: " + err.Error(),
		})
	}

	return c.JSON(http.StatusOK, map[string]string{
		"status": "ok",
	})
}

// getErrorLogNodes handles GET /error-logs/nodes - returns all nodes that have error logs
func getErrorLogNodes(c echo.Context) error {
	nodes, err := common.GetKnownNodes()
	if err != nil {
		logger.Error("Failed to get known nodes", "error", err)
		return c.JSON(http.StatusInternalServerError, map[string]string{
			"error": "Failed to retrieve known nodes: " + err.Error(),
		})
	}

	logNodes, err := common.GetErrorLogNodeIDs()
	if err != nil {
		return c.JSON(http.StatusInternalServerError, map[string]string{"error": "Failed to list retained log nodes"})
	}
	nodes = append(append([]string{}, nodes...), logNodes...)
	slices.Sort(nodes)
	nodes = slices.Compact(nodes)

	response := map[string]interface{}{
		"nodes": nodes,
		"count": len(nodes),
	}

	return c.JSON(http.StatusOK, response)
}

// getClusterErrorLogs - DEPRECATED: Use getErrorLogs instead
// This endpoint is kept for backward compatibility but redirects to the unified endpoint
func getClusterErrorLogs(c echo.Context) error {
	logger.Info("getClusterErrorLogs called - redirecting to unified getErrorLogs endpoint")
	return getErrorLogs(c)
}
