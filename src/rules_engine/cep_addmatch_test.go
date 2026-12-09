package rules_engine

// SequenceState.AddMatch keeps StageMatches sorted by timestamp. The insertion
// position used to be found with a forward scan, which walks the whole slice on
// every in-order arrival (the normal case). It now scans from the tail.
//
// These tests pin the equivalence with the forward scan and quantify the change.

import (
	"math/rand"
	"testing"
)

// addMatchForwardScan is the previous implementation, kept as a reference so the
// two can be compared directly.
func addMatchForwardScan(matches []StageMatch, match StageMatch) []StageMatch {
	insertIdx := len(matches)
	for i, m := range matches {
		if match.Timestamp < m.Timestamp {
			insertIdx = i
			break
		}
	}
	matches = append(matches, StageMatch{})
	copy(matches[insertIdx+1:], matches[insertIdx:])
	matches[insertIdx] = match
	return matches
}

func TestAddMatchMatchesForwardScan(t *testing.T) {
	rng := rand.New(rand.NewSource(1))

	for round := 0; round < 200; round++ {
		var want, got []StageMatch

		// Deliberately mix in-order arrivals with duplicates and out-of-order
		// ones so the equal-timestamp boundary is exercised.
		var ts int64 = 0
		for i := 0; i < 40; i++ {
			switch rng.Intn(4) {
			case 0:
				ts += 0 // duplicate timestamp
			case 1:
				ts += int64(rng.Intn(5)) // small forward step
			case 2:
				ts -= int64(rng.Intn(5)) // out of order
			default:
				ts += 10
			}
			match := StageMatch{Timestamp: ts}

			want = addMatchForwardScan(want, match)

			state := &SequenceState{StageMatches: map[int][]StageMatch{0: got}}
			state.AddMatch(0, match)
			got = state.StageMatches[0]
		}

		if len(got) != len(want) {
			t.Fatalf("round %d: length %d != %d", round, len(got), len(want))
		}
		for i := range want {
			if got[i].Timestamp != want[i].Timestamp {
				t.Fatalf("round %d index %d: %d != %d", round, i, got[i].Timestamp, want[i].Timestamp)
			}
		}
	}
}

// Fill a reusable buffer so the measurement is the placement scan itself, not
// the slice copy. In-order arrivals need no element shift, so append/copy are
// no-ops and the only work is finding the insertion index.
func BenchmarkAddMatch_ForwardScan(b *testing.B) {
	const depth = 256
	buf := make([]StageMatch, depth, depth+1)
	for i := range buf {
		buf[i] = StageMatch{Timestamp: int64(i)}
	}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		_ = addMatchForwardScan(buf[:depth:depth+1], StageMatch{Timestamp: depth})
	}
}

func BenchmarkAddMatch_TailScan(b *testing.B) {
	const depth = 256
	buf := make([]StageMatch, depth, depth+1)
	for i := range buf {
		buf[i] = StageMatch{Timestamp: int64(i)}
	}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		state := &SequenceState{StageMatches: map[int][]StageMatch{0: buf[: depth : depth+1]}}
		state.AddMatch(0, StageMatch{Timestamp: depth})
	}
}
