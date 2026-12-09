package rules_engine

import (
	"AgentSmith-HUB/common"
)

const defaultMaskReplacement = "[REDACTED]"

// maskReplace applies the mask pattern to text. Replacement expansion is the
// shared Rust-engine implementation, so mask no longer carries a second regex
// dialect for "$" templates.
func maskReplace(mask Mask, text string) string {
	if mask.Pattern == nil {
		return defaultMaskReplacement
	}
	return common.ReplaceAll(mask.Pattern, text, mask.Replacement)
}

// maskTarget stops at the first non-object ancestor so schema drift cannot
// expose the object as a string or array on a path meant to be masked.
func maskTarget(data map[string]interface{}, path []string) ([]string, interface{}) {
	for i, key := range path {
		value := data[key]
		if value == nil || i == len(path)-1 {
			return path, value
		}
		child, ok := value.(map[string]interface{})
		if !ok {
			return path[:i+1], value
		}
		data = child
	}
	return nil, nil
}

func executeMask(mask Mask, memo *writeMemo, data map[string]interface{}, extraCap int) map[string]interface{} {
	target, value := maskTarget(data, mask.FieldPath)
	if value == nil {
		return nil
	}

	text, isString := value.(string)
	replacement := mask.Replacement
	switch {
	case len(target) < len(mask.FieldPath):
		replacement = defaultMaskReplacement
	case mask.Pattern != nil && isString:
		replacement = maskReplace(mask, text)
	case mask.Pattern != nil:
		replacement = defaultMaskReplacement
	}
	if isString && text == replacement {
		return nil
	}

	// Only the path leading to the masked field is privatized; the rest of the
	// event stays shared with the caller.
	data = memo.prepare(data, target, extraCap)
	parent := data
	for _, key := range target[:len(target)-1] {
		parent = parent[key].(map[string]interface{})
	}
	parent[target[len(target)-1]] = replacement
	return data
}
