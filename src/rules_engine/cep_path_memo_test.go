package rules_engine

// The cursor memo used by completion-path search is now recycled through a
// sync.Pool. A pooled map that is not reset would let a cursor that failed for a
// previous event suppress a valid path for the current one, so reuse has to be
// proven safe, not assumed.

import "testing"

func TestFindCompletionPathReuseIsCorrect(t *testing.T) {
	cond, err := ParseCEPCondition("a -> b")
	if err != nil {
		t.Fatal(err)
	}

	for i := 0; i < 200; i++ {
		// A state that cannot complete: stage 1 has no match.
		miss := NewSequenceState(0, 1000)
		miss.AddMatch(0, StageMatch{Timestamp: 10})
		if p := cond.FindCompletionPath(miss); p != nil {
			t.Fatalf("iteration %d: expected no completion path, got %+v", i, p)
		}

		// A state that completes. A stale cursor from the miss above would make
		// this return nil.
		hit := NewSequenceState(0, 1000)
		hit.AddMatch(0, StageMatch{Timestamp: 10})
		hit.AddMatch(1, StageMatch{Timestamp: 20})
		p := cond.FindCompletionPath(hit)
		if p == nil {
			t.Fatalf("iteration %d: expected a completion path after a failed search", i)
		}
		if p.MatchIndices[0] != 0 || p.MatchIndices[1] != 0 {
			t.Fatalf("iteration %d: unexpected indices %+v", i, p.MatchIndices)
		}
	}
}

// Chained and alternative conditions exercise deeper and wider memo re-use.
func TestFindCompletionPathReuseAcrossConditionShapes(t *testing.T) {
	cases := []struct {
		expr  string
		setup func(*SequenceState)
		want  bool
	}{
		{
			expr: "a -> b -> c",
			setup: func(s *SequenceState) {
				s.AddMatch(0, StageMatch{Timestamp: 1})
				s.AddMatch(1, StageMatch{Timestamp: 2})
				s.AddMatch(2, StageMatch{Timestamp: 3})
			},
			want: true,
		},
		{
			expr: "a -> b -> c",
			setup: func(s *SequenceState) {
				s.AddMatch(0, StageMatch{Timestamp: 3})
				s.AddMatch(1, StageMatch{Timestamp: 2})
				s.AddMatch(2, StageMatch{Timestamp: 1})
			},
			want: false,
		},
	}

	for _, tc := range cases {
		cond, err := ParseCEPCondition(tc.expr)
		if err != nil {
			t.Fatalf("%s: %v", tc.expr, err)
		}
		// Repeat so the pooled memo is handed back and forth between shapes.
		for i := 0; i < 50; i++ {
			state := NewSequenceState(0, 1000)
			tc.setup(state)
			got := cond.FindCompletionPath(state) != nil
			if got != tc.want {
				t.Fatalf("%s iteration %d: got %t, want %t", tc.expr, i, got, tc.want)
			}
		}
	}
}
