package logger

import (
	"errors"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"
)

func TestRedisHandlerPreservesBoundFieldsAndCaller(t *testing.T) {
	entries := make(chan RedisErrorLogEntry, 2)
	handler := NewRedisErrorLogHandler(slog.NewJSONHandler(io.Discard, nil), "plugin", "fixture-node",
		func(entry RedisErrorLogEntry) error {
			entries <- entry
			return nil
		})
	log := slog.New(handler).With("plugin", "fixture")
	log.WithGroup("execution").With("project", "audit").Warn("retry", "reason", errors.New("unavailable"))
	log.Error("failed", "error", errors.New("timeout"))
	results := make(map[string]RedisErrorLogEntry)
	for range 2 {
		select {
		case entry := <-entries:
			results[entry.Message] = entry
		case <-time.After(time.Second):
			t.Fatal("missing log entry")
		}
	}
	failed := results["failed"]
	if failed.Error != "timeout" || failed.Details["plugin"] != "fixture" || failed.Line <= 0 ||
		!strings.HasSuffix(failed.File, "redis_handler_test.go") || !strings.Contains(failed.Function, "TestRedisHandler") {
		t.Fatalf("error metadata not preserved: %+v", failed)
	}
	retry := results["retry"]
	fields, ok := retry.Details["execution"].(map[string]interface{})
	if retry.Level != "WARN" || !ok || fields["project"] != "audit" || fields["reason"] != "unavailable" {
		t.Fatalf("bound group or warning missing: %+v", retry)
	}
}
