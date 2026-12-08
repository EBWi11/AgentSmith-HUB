package rules_engine

import (
	"AgentSmith-HUB/common"
	"maps"
)

const defaultMaskReplacement = "[REDACTED]"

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

func executeMask(mask Mask, copied bool, data map[string]interface{}) map[string]interface{} {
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
		replacement = mask.Pattern.ReplaceAllString(text, replacement)
	case mask.Pattern != nil:
		replacement = defaultMaskReplacement
	}
	if isString && text == replacement {
		return nil
	}

	if !copied {
		data = common.MapDeepCopy(data)
	}
	parent := data
	for _, key := range target[:len(target)-1] {
		child := parent[key].(map[string]interface{})
		if copied {
			// Prior operations may have attached a shared map, such as a CEP snapshot.
			child = maps.Clone(child)
			parent[key] = child
		}
		parent = child
	}
	parent[target[len(target)-1]] = replacement
	return data
}
