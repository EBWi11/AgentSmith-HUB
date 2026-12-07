package rules_engine

import (
	"testing"
	"time"
)

func TestCEPEventTimeWindowUsesSelectedStart(t *testing.T) {
	cond, err := ParseCEPCondition("a -> b -> c")
	if err != nil {
		t.Fatal(err)
	}
	cond.eventTimeWindow = 30 * time.Second
	state := NewSequenceState(100, 500)
	state.AddMatch(0, StageMatch{Timestamp: int64(time.Second), HasEventTime: true})
	state.AddMatch(0, StageMatch{Timestamp: int64(20 * time.Second), HasEventTime: true})
	state.AddMatch(1, StageMatch{Timestamp: int64(25 * time.Second), HasEventTime: true})
	state.AddMatch(2, StageMatch{Timestamp: int64(50 * time.Second), HasEventTime: true})
	serialized, err := serializeState(state)
	if err != nil {
		t.Fatal(err)
	}
	state, err = decompressState(serialized)
	if err != nil {
		t.Fatal(err)
	}
	path := cond.FindCompletionPath(state)
	if path == nil || path.MatchIndices[0] != 1 {
		t.Fatalf("expected the later start to be selected, got %+v", path)
	}
}

func TestCEPEventTimeWindowWithProcessingTimeFallback(t *testing.T) {
	cond, err := ParseCEPCondition("a -> b -> c")
	if err != nil {
		t.Fatal(err)
	}
	cond.eventTimeWindow = 30 * time.Second
	state := NewSequenceState(100, 500)
	state.AddMatch(0, StageMatch{Timestamp: int64(time.Second), HasEventTime: true})
	state.AddMatch(1, StageMatch{Timestamp: int64(20 * time.Second)})
	state.AddMatch(2, StageMatch{Timestamp: int64(40 * time.Second), HasEventTime: true})
	if cond.FindCompletionPath(state) != nil {
		t.Fatal("the two event timestamps exceed the window")
	}
	state.AddMatch(2, StageMatch{Timestamp: int64(50 * time.Second)})
	path := cond.FindCompletionPath(state)
	if path == nil || path.MatchIndices[2] != 1 {
		t.Fatalf("expected the candidate using processing time to match, got %+v", path)
	}
}

func TestCEPEventTimeWindowAtAbsenceDeadline(t *testing.T) {
	cond, err := ParseCEPCondition("a -> b -> !c")
	if err != nil {
		t.Fatal(err)
	}
	cond.eventTimeWindow = 30 * time.Second
	for _, tc := range []struct {
		name      string
		b, c      time.Duration
		wantMatch bool
	}{
		{"out of window absence event", 20 * time.Second, 32 * time.Second, true},
		{"absence event on the boundary", 20 * time.Second, 31 * time.Second, false},
		{"required stage outside the window", 32 * time.Second, 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			state := NewSequenceState(100, 500)
			state.AddMatch(0, StageMatch{Timestamp: int64(time.Second), HasEventTime: true})
			state.AddMatch(1, StageMatch{Timestamp: int64(tc.b), HasEventTime: true})
			if tc.c != 0 {
				state.AddMatch(2, StageMatch{Timestamp: int64(tc.c), HasEventTime: true})
			}
			if cond.FindCompletionPath(state) != nil || cond.FindAbsenceCompletionPath(state, 499) != nil {
				t.Fatal("trailing absence must wait for the processing deadline")
			}
			if got := cond.FindAbsenceCompletionPath(state, 500) != nil; got != tc.wantMatch {
				t.Fatalf("match at the deadline = %t, want %t", got, tc.wantMatch)
			}
		})
	}
}
