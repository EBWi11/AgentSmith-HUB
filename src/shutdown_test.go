package main

import (
	"testing"
	"time"
)

func TestShutdownGracePeriod(t *testing.T) {
	for raw, want := range map[string]time.Duration{"": 90 * time.Second, "0": 90 * time.Second, "-1s": 90 * time.Second, "bad": 90 * time.Second, "3m": 3 * time.Minute} {
		t.Setenv("HUB_SHUTDOWN_TIMEOUT", raw)
		if got := shutdownGracePeriod(); got != want {
			t.Errorf("%q: got %s want %s", raw, got, want)
		}
	}
}
