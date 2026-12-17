package main

import (
	"testing"
	"time"
)

func TestShutdownGracePeriod(t *testing.T) {
	for raw, want := range map[string]time.Duration{"": 300 * time.Second, "0": 300 * time.Second, "-1s": 300 * time.Second, "bad": 300 * time.Second, "3m": 3 * time.Minute} {
		t.Setenv("HUB_SHUTDOWN_TIMEOUT", raw)
		if got := shutdownGracePeriod(); got != want {
			t.Errorf("%q: got %s want %s", raw, got, want)
		}
	}
}
