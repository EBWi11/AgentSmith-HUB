package rules_engine

import (
	"sync"
	"time"
)

type testThresholdCount struct {
	value     int64
	expiresAt time.Time
}

// Test state implements the Redis-backed threshold semantics within a request.
type testThresholdState struct {
	mu      sync.Mutex
	sums    map[string]testThresholdCount
	classes map[string]map[string]time.Time
}

func (r *Ruleset) thresholdSum(threshold *Threshold, key string, value int) (bool, error) {
	if threshold.LocalCache {
		return r.LocalCacheFRQSum(key, value, threshold.RangeInt, threshold.Value)
	}
	if !r.isolatedTestState {
		return RedisFRQSum(key, value, threshold.RangeInt, threshold.Value)
	}

	state := &r.testThresholds
	state.mu.Lock()
	defer state.mu.Unlock()
	if state.sums == nil {
		state.sums = make(map[string]testThresholdCount)
	}
	now := time.Now()
	count := state.sums[key]
	if !count.expiresAt.After(now) {
		state.sums[key] = testThresholdCount{int64(value), now.Add(time.Duration(threshold.RangeInt) * time.Second)}
		return false, nil
	}
	count.value += int64(value)
	if count.value > int64(threshold.Value) {
		delete(state.sums, key)
		return true, nil
	}
	state.sums[key] = count
	return false, nil
}

func (r *Ruleset) thresholdClassify(threshold *Threshold, itemKey, groupKey string) (bool, error) {
	if threshold.LocalCache {
		return r.LocalCacheFRQClassify(itemKey, groupKey, threshold.RangeInt, threshold.Value)
	}
	if !r.isolatedTestState {
		return RedisFRQClassify(itemKey, groupKey, threshold.RangeInt, threshold.Value)
	}

	state := &r.testThresholds
	state.mu.Lock()
	defer state.mu.Unlock()
	if state.classes == nil {
		state.classes = make(map[string]map[string]time.Time)
	}
	group := state.classes[groupKey]
	if group == nil {
		group = make(map[string]time.Time)
		state.classes[groupKey] = group
	}
	now := time.Now()
	for key, expiry := range group {
		if !expiry.After(now) {
			delete(group, key)
		}
	}
	group[itemKey] = now.Add(time.Duration(threshold.RangeInt) * time.Second)
	if len(group) > threshold.Value {
		delete(state.classes, groupKey)
		return true, nil
	}
	return false, nil
}
