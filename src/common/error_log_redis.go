package common

import (
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
)

// ErrorLogEntry represents an error log entry for Redis storage
type ErrorLogEntry struct {
	Timestamp time.Time              `json:"timestamp"`
	Level     string                 `json:"level"`
	Message   string                 `json:"message"`
	Source    string                 `json:"source"` // "hub" or "plugin"
	NodeID    string                 `json:"node_id"`
	Function  string                 `json:"function,omitempty"`
	File      string                 `json:"file,omitempty"`
	Line      int                    `json:"line,omitempty"`
	Error     string                 `json:"error,omitempty"`
	Details   map[string]interface{} `json:"details,omitempty"`
}

type ErrorLogFilter struct {
	NodeID, Source, Level, Keyword, Plugin, RunID, Project string
	StartTime, EndTime                                     time.Time
	Limit, Offset                                          int
}

type ErrorLogSummary struct {
	OtherFailures   int            `json:"other_failures"`
	ProjectFailures map[string]int `json:"project_failures"`
}

const (
	errorLogPrefix     = "cluster:error_logs:"
	agentToolLogPrefix = "cluster:agent_tool_logs:"
	errorLogMaxEntries = 10000
	errorLogTTL        = 14 * 24 * time.Hour
)

func WriteErrorLogToRedis(entry ErrorLogEntry) error {
	if rdb == nil {
		return fmt.Errorf("Redis client not initialized")
	}
	data, err := json.Marshal(entry)
	if err != nil {
		return fmt.Errorf("failed to marshal log entry: %w", err)
	}

	prefix := errorLogPrefix
	if entry.Source == "agent" {
		prefix = agentToolLogPrefix
	}
	key := prefix + entry.NodeID
	_, err = rdb.Pipelined(ctx, func(pipe redis.Pipeliner) error {
		pipe.LPush(ctx, key, data)
		pipe.LTrim(ctx, key, 0, errorLogMaxEntries-1)
		pipe.Expire(ctx, key, errorLogTTL)
		return nil
	})
	return err
}

// Include legacy agent tool records from the shared log list.
func errorLogKeys(nodeID, source string) ([]string, error) {
	keys := make([]string, 0)
	for _, prefix := range []string{errorLogPrefix, agentToolLogPrefix} {
		if prefix == agentToolLogPrefix && source != "" && source != "all" && source != "other" && source != "agent" {
			continue
		}
		if nodeID != "" && nodeID != "all" {
			keys = append(keys, prefix+nodeID)
			continue
		}
		found, err := RedisKeys(prefix + "*")
		if err != nil {
			return nil, err
		}
		keys = append(keys, found...)
	}
	slices.Sort(keys)
	return slices.Compact(keys), nil
}

// GetErrorLogsFromRedis retrieves retained logs without filtering.
func GetErrorLogsFromRedis(nodeID string, limit, offset int) ([]ErrorLogEntry, error) {
	if rdb == nil {
		return nil, fmt.Errorf("Redis client not initialized")
	}
	keys, err := errorLogKeys(nodeID, "")
	if err != nil {
		return nil, err
	}
	logs := make([]ErrorLogEntry, 0)
	for _, key := range keys {
		entries, err := getErrorLogsFromKey(key, errorLogMaxEntries, 0)
		if err != nil {
			return nil, err
		}
		logs = append(logs, entries...)
	}
	sort.SliceStable(logs, func(i, j int) bool { return logs[i].Timestamp.After(logs[j].Timestamp) })
	offset = max(offset, 0)
	if offset >= len(logs) {
		return []ErrorLogEntry{}, nil
	}
	if limit <= 0 {
		return logs[offset:], nil
	}
	return logs[offset : offset+min(limit, len(logs)-offset)], nil
}

// GetErrorLogsFromRedisWithFilter filters retained logs before applying pagination.
func GetErrorLogsFromRedisWithFilter(filter ErrorLogFilter, projectsBySequence map[string][]string) ([]ErrorLogEntry, int, error) {
	if filter.StartTime.IsZero() && filter.EndTime.IsZero() && filter.RunID == "" {
		filter.EndTime = time.Now()
		filter.StartTime = filter.EndTime.Add(-time.Hour)
	}
	filter.Keyword = strings.ToLower(strings.TrimSpace(filter.Keyword))
	matches := make([]ErrorLogEntry, 0)
	err := visitErrorLogs(filter, func(entry ErrorLogEntry) {
		if filter.Project == "" || slices.Contains(entry.projectIDs(projectsBySequence), filter.Project) {
			matches = append(matches, entry)
		}
	})
	if err != nil {
		return nil, 0, err
	}
	sort.SliceStable(matches, func(i, j int) bool {
		return matches[i].Timestamp.After(matches[j].Timestamp)
	})
	total := len(matches)
	offset := max(filter.Offset, 0)
	if offset >= total || filter.Limit <= 0 {
		return []ErrorLogEntry{}, total, nil
	}
	return matches[offset : offset+min(filter.Limit, total-offset)], total, nil
}

// SummarizeErrorLogs counts the same retained error records that can be opened in the log view.
func SummarizeErrorLogs(nodeID string, start, end time.Time, projectsBySequence map[string][]string) (ErrorLogSummary, error) {
	summary := ErrorLogSummary{ProjectFailures: make(map[string]int)}
	err := visitErrorLogs(ErrorLogFilter{NodeID: nodeID, StartTime: start, EndTime: end}, func(entry ErrorLogEntry) {
		if entry.Source != "plugin" {
			summary.OtherFailures++
		}
		for _, project := range entry.projectIDs(projectsBySequence) {
			summary.ProjectFailures[project]++
		}
	})
	return summary, err
}

func (entry ErrorLogEntry) projectIDs(projectsBySequence map[string][]string) []string {
	if project, _ := entry.Details["project_id"].(string); project != "" {
		return []string{project}
	}
	// Legacy SLS logs use "project" for the remote destination.
	if project, _ := entry.Details["project"].(string); project != "" && entry.Details["logstore"] == nil {
		return []string{project}
	}
	sequence, _ := entry.Details["project_node_sequence"].(string)
	return projectsBySequence[sequence]
}

func visitErrorLogs(filter ErrorLogFilter, visit func(ErrorLogEntry)) error {
	if rdb == nil {
		return fmt.Errorf("Redis client not initialized")
	}
	keys, err := errorLogKeys(filter.NodeID, filter.Source)
	if err != nil {
		return err
	}
	for _, key := range keys {
		entries, err := getErrorLogsFromKey(key, errorLogMaxEntries, 0)
		if err != nil {
			return err
		}
		for _, entry := range entries {
			switch filter.Source {
			case "", "all":
			case "other":
				if entry.Source == "plugin" {
					continue
				}
			default:
				if filter.Source != entry.Source {
					continue
				}
			}
			if !filter.StartTime.IsZero() && entry.Timestamp.Before(filter.StartTime) ||
				!filter.EndTime.IsZero() && entry.Timestamp.After(filter.EndTime) {
				continue
			}
			if !matchesLogLevel(entry.Level, filter.Level) {
				continue
			}
			if filter.Plugin != "" {
				name, _ := entry.Details["plugin"].(string)
				if name == "" {
					name, _ = entry.Details["name"].(string)
				}
				if entry.Source != "plugin" || name != filter.Plugin {
					continue
				}
			}
			entryRunID, _ := entry.Details["run_id"].(string)
			if filter.RunID != "" && (entry.Source != "agent" || entryRunID != filter.RunID) {
				continue
			}
			if filter.Keyword != "" && !entry.matchesKeyword(filter.Keyword) {
				continue
			}
			visit(entry)
		}
	}

	return nil
}

func matchesLogLevel(level, filter string) bool {
	if filter == "all" {
		return true
	}
	level = strings.ToUpper(strings.TrimSpace(level))
	if level == "ERROR" || level == "FATAL" || strings.HasPrefix(level, "ERROR+") {
		return true
	}
	return filter == "warn" && (level == "WARN" || level == "WARNING" || strings.HasPrefix(level, "WARN+"))
}

func (entry ErrorLogEntry) matchesKeyword(keyword string) bool {
	for _, value := range []string{entry.Message, entry.Function, entry.File, entry.Error, entry.Source, entry.NodeID} {
		if strings.Contains(strings.ToLower(value), keyword) {
			return true
		}
	}
	details, err := json.Marshal(entry.Details)
	return err == nil && strings.Contains(strings.ToLower(string(details)), keyword)
}

// GetErrorLogNodeIDs returns nodes with retained structured logs, including departed nodes.
func GetErrorLogNodeIDs() ([]string, error) {
	if rdb == nil {
		return nil, fmt.Errorf("Redis client not initialized")
	}
	keys, err := errorLogKeys("", "")
	if err != nil {
		return nil, err
	}
	nodes := make([]string, 0, len(keys))
	for _, key := range keys {
		node := strings.TrimPrefix(strings.TrimPrefix(key, errorLogPrefix), agentToolLogPrefix)
		if node != "" {
			nodes = append(nodes, node)
		}
	}
	slices.Sort(nodes)
	return slices.Compact(nodes), nil
}

// getErrorLogsFromKey retrieves error logs from a specific Redis key
func getErrorLogsFromKey(key string, limit int, offset int) ([]ErrorLogEntry, error) {
	// Calculate Redis range parameters
	start := int64(offset)
	stop := int64(-1) // -1 means get all from start
	if limit > 0 {
		stop = start + int64(limit) - 1
	}

	// Get entries from Redis list
	jsonEntries, err := RedisLRange(key, start, stop)
	if err != nil {
		return nil, fmt.Errorf("failed to get error logs from Redis: %w", err)
	}

	// Pre-allocate slice with exact capacity to avoid reallocations
	entries := make([]ErrorLogEntry, 0, len(jsonEntries))

	// Parse JSON entries
	for _, jsonEntry := range jsonEntries {
		var entry ErrorLogEntry
		if err := json.Unmarshal([]byte(jsonEntry), &entry); err != nil {
			continue // Skip invalid entries
		}
		entries = append(entries, entry)
	}

	return entries, nil
}

// GetErrorLogStats returns statistics about error logs in Redis
func GetErrorLogStats() (map[string]int, error) {
	if rdb == nil {
		return nil, fmt.Errorf("Redis client not initialized")
	}

	stats := make(map[string]int)
	pattern := "cluster:error_logs:*"
	keys, err := RedisKeys(pattern)
	if err != nil {
		return nil, fmt.Errorf("failed to get error log keys: %w", err)
	}

	for _, key := range keys {
		// Extract node ID from key
		nodeID := strings.TrimPrefix(strings.TrimPrefix(key, errorLogPrefix), agentToolLogPrefix)

		// Get list length
		length, err := rdb.LLen(ctx, key).Result()
		if err != nil {
			continue
		}

		stats[nodeID] += int(length)
	}

	return stats, nil
}
