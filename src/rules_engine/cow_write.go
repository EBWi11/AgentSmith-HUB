package rules_engine

// Copy-on-write write preparation.
//
// The engine copies an event before a rule mutates it. That copy only needs to
// own what the rule actually writes: the root map plus every intermediate
// object along the write paths. Everything else stays shared with the caller.
//
// Safety invariant: a shared subtree is read-only. Every write goes through
// writeMemo.prepare first, so the map it writes into is always private to the
// rule currently running.

import "maps"

// cloneRootOnWrite privatizes the top-level map and shares all values.
//
// A nil event yields an owned empty map, matching what the previous
// deep-copy-always path produced: rule writes never see a nil map.
func cloneRootOnWrite(data map[string]interface{}, extraCap int) map[string]interface{} {
	if data == nil {
		return make(map[string]interface{}, extraCap)
	}
	if extraCap <= 0 {
		return maps.Clone(data)
	}
	root := make(map[string]interface{}, len(data)+extraCap)
	for k, v := range data {
		root[k] = v
	}
	return root
}

// privatizePath clones every intermediate object along path so that the final
// key can be written in place. The root must already be private.
//
// When an intermediate value is not an object the walk stops: the caller then
// writes at that level, which is already private because its parent was just
// cloned.
func privatizePath(root map[string]interface{}, path []string) map[string]interface{} {
	return privatizePathFrom(root, path, 0)
}

// privatizePathFrom is privatizePath for a path whose first `from` levels are
// already private, so they are walked instead of cloned.
func privatizePathFrom(root map[string]interface{}, path []string, from int) map[string]interface{} {
	cur := root
	for i := 0; i < from && i < len(path)-1; i++ {
		child, ok := cur[path[i]].(map[string]interface{})
		if !ok {
			// The recorded prefix no longer matches the data; rebuild from the
			// root rather than trusting a stale depth.
			return privatizePath(root, path)
		}
		cur = child
	}
	for i := from; i < len(path)-1; i++ {
		child, ok := cur[path[i]].(map[string]interface{})
		if !ok {
			break
		}
		next := maps.Clone(child)
		if next == nil {
			next = make(map[string]interface{}, 1)
		}
		cur[path[i]] = next
		cur = next
	}
	return root
}

// writeMemoMaxPrefixes bounds the memo. Past this point writes simply clone
// again, which is correct—just not deduplicated. The storage is inline so a
// rule that writes once pays nothing for the memo.
const writeMemoMaxPrefixes = 8

// writeMemo tracks which parts of the working event the current rule has
// already privatized, so a second write under the same prefix does not clone
// the same objects again.
//
// It is scoped to one rule execution. The zero value means "the root is still
// shared with the caller and nothing is privatized yet".
//
// Recorded paths are stored without copying. Every caller passes a path that
// comes from the compiled ruleset (a mask field path or a del path list) and
// that slice is immutable for the ruleset's lifetime.
type writeMemo struct {
	rooted   bool
	count    int
	prefixes [writeMemoMaxPrefixes][]string
}

// prepare returns a map that owns path. The root and the missing part of the
// path are cloned at most once per rule execution.
func (w *writeMemo) prepare(data map[string]interface{}, path []string, extraCap int) map[string]interface{} {
	if !w.rooted {
		data = cloneRootOnWrite(data, extraCap)
		w.rooted = true
		w.count = 0
	}
	if len(path) <= 1 {
		return data
	}
	parent := path[:len(path)-1]
	depth := 0
	for i := 0; i < w.count; i++ {
		if prefix := w.prefixes[i]; len(prefix) > depth && pathHasPrefix(parent, prefix) {
			depth = len(prefix)
		}
	}
	if depth < len(parent) {
		data = privatizePathFrom(data, path, depth)
	}
	w.record(parent)
	return data
}

// prepareField is prepare for a write to a single top-level field. Such a write
// only needs an owned root: it replaces data[field] wholesale, so there is no
// intermediate level to privatize or remember.
func (w *writeMemo) prepareField(data map[string]interface{}, extraCap int) map[string]interface{} {
	if !w.rooted {
		data = cloneRootOnWrite(data, extraCap)
		w.rooted = true
		w.count = 0
	}
	return data
}

// prepareMany is prepare for operations that write several paths, such as del.
func (w *writeMemo) prepareMany(data map[string]interface{}, paths [][]string, extraCap int) map[string]interface{} {
	for _, path := range paths {
		data = w.prepare(data, path, extraCap)
		extraCap = 0
	}
	return data
}

// record remembers that parent is private, so later writes under it can skip
// cloning those levels.
func (w *writeMemo) record(parent []string) {
	if len(parent) == 0 || w.count >= writeMemoMaxPrefixes {
		return
	}
	for i := 0; i < w.count; i++ {
		if existing := w.prefixes[i]; len(existing) == len(parent) && pathHasPrefix(parent, existing) {
			return
		}
	}
	w.prefixes[w.count] = parent
	w.count++
}

// invalidateTop drops memo entries below a top-level key whose subtree was just
// replaced. A write to a single-segment path replaces data[path[0]] entirely,
// so anything recorded underneath it is stale.
func (w *writeMemo) invalidateTop(key string) {
	kept := 0
	for i := 0; i < w.count; i++ {
		prefix := w.prefixes[i]
		if prefix[0] == key {
			continue
		}
		w.prefixes[kept] = prefix
		kept++
	}
	w.clearFrom(kept)
}

// invalidateUnder drops memo entries at or below a deleted path.
func (w *writeMemo) invalidateUnder(path []string) {
	kept := 0
	for i := 0; i < w.count; i++ {
		prefix := w.prefixes[i]
		if pathHasPrefix(prefix, path) {
			continue
		}
		w.prefixes[kept] = prefix
		kept++
	}
	w.clearFrom(kept)
}

// clearFrom drops references past the live range so a memo cannot keep a
// superseded path alive longer than it is usable.
func (w *writeMemo) clearFrom(live int) {
	for i := live; i < w.count; i++ {
		w.prefixes[i] = nil
	}
	w.count = live
}

// resetRooted marks data as owned by the rule but forgets every recorded
// prefix. Used when a plugin returns a replacement root map: the map is ours to
// write, but none of the previously privatized paths exist in it.
func (w *writeMemo) resetRooted() {
	w.rooted = true
	w.clearFrom(0)
}

// pathHasPrefix reports whether prefix is a prefix of path.
func pathHasPrefix(path, prefix []string) bool {
	if len(prefix) > len(path) {
		return false
	}
	for i := range prefix {
		if path[i] != prefix[i] {
			return false
		}
	}
	return true
}

// ruleWriteExtraCapacity returns how many extra top-level slots this rule's
// writes may add. Only the first path segment matters: writes below it replace
// keys inside a privatized subtree. Two slots are reserved for the hit markers
// appended after the operations run.
func ruleWriteExtraCapacity(rule *Rule) int {
	roots := make(map[string]struct{}, len(rule.AppendsMap)+len(rule.ModifyMap)+len(rule.MaskMap))
	for _, op := range rule.AppendsMap {
		if op.FieldName != "" {
			roots[op.FieldName] = struct{}{}
		}
	}
	for _, op := range rule.ModifyMap {
		if op.FieldName != "" {
			roots[op.FieldName] = struct{}{}
		}
	}
	for _, mask := range rule.MaskMap {
		if len(mask.FieldPath) > 0 {
			roots[mask.FieldPath[0]] = struct{}{}
		}
	}
	return len(roots) + 2
}
