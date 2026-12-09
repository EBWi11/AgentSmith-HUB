package rules_engine

import (
	"AgentSmith-HUB/common"
	"AgentSmith-HUB/logger"
	"fmt"
	"strconv"
	"strings"
	"time"

	regexp "github.com/BurntSushi/rure-go"
)

// RedisFRQSum performs frequency sum aggregation using Redis
// groupByKey: Redis key for grouping
// sumData: Value to add to the sum
// rangeInt: Time range in seconds
// threshold: Threshold value to trigger
// Returns: true if threshold is exceeded, false otherwise
func RedisFRQSum(groupByKey string, sumData int, rangeInt int, threshold int) (bool, error) {
	var res = false
	redisSetNXRes, err := common.RedisSetNX(groupByKey, sumData, rangeInt)
	if err != nil {
		return false, fmt.Errorf("failed to set Redis key %s: %w", groupByKey, err)
	}

	if !redisSetNXRes {
		groupByValue, err := common.RedisIncrby(groupByKey, int64(sumData))
		if err != nil {
			return false, fmt.Errorf("failed to increment Redis key %s: %w", groupByKey, err)
		} else {
			if groupByValue > int64(threshold) {
				res = true
				if err := common.RedisDel(groupByKey); err != nil {
					logger.Error("Failed to delete Redis key", "key", groupByKey, "error", err)
				}
			}
		}
	}
	return res, nil
}

// LocalCacheFRQSum performs frequency sum aggregation using local cache.
// groupByKey: Cache key for grouping
// sumData: Value to add to the sum
// rangeInt: Time range in seconds
// threshold: Threshold value to trigger
// Returns: true if threshold is exceeded, false otherwise
func (r *Ruleset) LocalCacheFRQSum(groupByKey string, sumData int, rangeInt int, threshold int) (bool, error) {
	if v, ok := r.Cache.Get(groupByKey); ok {
		if v+sumData > threshold {
			r.Cache.Del(groupByKey)
			return true, nil
		}
		if ttl, exists := r.Cache.GetTTL(groupByKey); exists {
			r.Cache.SetWithTTL(groupByKey, v+sumData, ttl)
		} else {
			r.Cache.SetWithTTL(groupByKey, v+sumData, time.Duration(rangeInt)*time.Second)
		}
		return false, nil
	}
	r.Cache.SetWithTTL(groupByKey, sumData, time.Duration(rangeInt)*time.Second)
	return false, nil
}

// RedisFRQClassify performs frequency classification using Redis
// tmpKey: Temporary key for tracking
// groupByKey: Base key for grouping
// rangeInt: Time range in seconds
// threshold: Threshold value to trigger
// Returns: true if threshold is exceeded, false otherwise
func RedisFRQClassify(tmpKey string, groupByKey string, rangeInt int, threshold int) (bool, error) {
	var res = false
	_, err := common.RedisSet(tmpKey, 1, rangeInt)
	if err != nil {
		return false, fmt.Errorf("failed to set Redis key %s: %w", tmpKey, err)
	}

	tmpRes, err := common.RedisKeys(groupByKey + "*")
	if err != nil {
		return false, fmt.Errorf("failed to get Redis keys matching %s*: %w", groupByKey, err)
	}

	if len(tmpRes) > threshold {
		res = true
		for i := range tmpRes {
			if err := common.RedisDel(tmpRes[i]); err != nil {
				logger.Error("Failed to delete Redis key", "key", tmpRes[i], "error", err)
			}
		}
	}
	return res, nil
}

func (r *Ruleset) LocalCacheFRQClassify(tmpKey string, groupByKey string, rangeInt int, threshold int) (bool, error) {
	if keys, ok := r.CacheForClassify.Get(groupByKey); ok {
		// keys is already a copy (returned by Get), safe to mutate
		for key := range keys {
			if _, okk := r.Cache.Get(key); !okk {
				delete(keys, key)
			}
		}

		keys[tmpKey] = true
		if len(keys) > threshold {
			for key := range keys {
				r.Cache.Del(key)
			}
			r.CacheForClassify.Del(groupByKey)
			return true, nil
		}
		r.CacheForClassify.SetWithTTL(groupByKey, keys, time.Duration(rangeInt*2)*time.Second)
		r.Cache.SetWithTTL(tmpKey, 1, time.Duration(rangeInt)*time.Second)
		return false, nil
	}
	keys := map[string]bool{tmpKey: true}
	r.Cache.SetWithTTL(tmpKey, 1, time.Duration(rangeInt)*time.Second)
	r.CacheForClassify.SetWithTTL(groupByKey, keys, time.Duration(rangeInt*2)*time.Second)
	return false, nil
}

// convertPluginArgument preserves all types for plugin consumption
// This allows plugins to work with original data types instead of strings
func convertPluginArgument(value interface{}) interface{} {
	if value == nil {
		return nil
	}

	// Keep all types as is, including complex objects
	return value
}

func GetPluginRealArgs(args []*PluginArg, data map[string]interface{}, cache map[string]common.CheckCoreCache) []interface{} {
	res := make([]interface{}, len(args))
	var copiedRawData map[string]interface{}
	for i, v := range args {
		switch v.Type {
		case 0:
			res[i] = v.Value
		case 1:
			key := v.Value.(string)
			keyList := v.KeyList
			if keyList == nil {
				keyList = common.StringToList(strings.TrimSpace(key))
			}
			// Get typed data for field reference
			if value, ok := GetCheckDataWithTypeFromCache(cache, key, data, keyList); !ok {
				// If field not found, return empty string
				res[i] = ""
			} else {
				res[i] = clonePluginContainerArg(convertPluginArgument(value))
			}
		case 2:
			if copiedRawData == nil {
				copiedRawData = common.MapDeepCopy(data)
			}
			res[i] = copiedRawData
		}
	}
	return res
}

// clonePluginContainerArg gives a plugin its own copy of a container argument.
//
// The engine shares subtrees between the caller's event and every rule's
// working copy, so a plugin that writes into an argument would otherwise
// corrupt the event or a sibling rule's result. Scalars are immutable and
// pass through unchanged.
func clonePluginContainerArg(value interface{}) interface{} {
	switch v := value.(type) {
	case map[string]interface{}, []interface{}:
		return common.MapDeepCopyAction(v)
	case []string:
		return append([]string(nil), v...)
	case map[string]string:
		cloned := make(map[string]string, len(v))
		for key, item := range v {
			cloned[key] = item
		}
		return cloned
	}
	return value
}

func getRuleValueFromRaw(cache map[string]common.CheckCoreCache, checkKey string, data map[string]interface{}) (string, bool) {
	checkKey = normalizeDynamicRefKey(checkKey)
	if entry, ok := cache[checkKey]; ok {
		return entry.Data, entry.Exist
	}
	return GetCheckDataFromCache(cache, checkKey, data, common.StringToList(checkKey[FromRawSymbolLen:]))
}

// replaceFromRawPlaceholders scans the input string and replaces all occurrences of
// dynamic references starting with "_$" (e.g., _$field, _$a.b.c) with
// their corresponding values extracted from data using the rule cache.
// If a field doesn't exist, the placeholder is kept as-is.
//
// Example:
//
//	input:  "Detected scanning behavior from _$src to _$dst"
//	output: "Detected scanning behavior from 192.168.1.1 to 10.0.0.1" (assuming data.src and data.dst exist)
//	if data.src exists but data.dst doesn't:
//	output: "Detected scanning behavior from 192.168.1.1 to _$dst"
func replaceFromRawPlaceholders(cache map[string]common.CheckCoreCache, input string, data map[string]interface{}) string {
	// Fast path: no marker
	if len(input) < 2 || (!strings.Contains(input, FromRawSymbol) && !strings.Contains(input, SequenceCtxSymbol)) {
		return input
	}

	// Use a builder to avoid excessive allocations
	var b strings.Builder
	b.Grow(len(input))

	for i := 0; i < len(input); {
		// Escape handling: "\_$" -> output "_$" literally
		if input[i] == '\\' {
			if i+2 < len(input) && input[i+1] == '_' && input[i+2] == '$' {
				b.WriteByte('_')
				b.WriteByte('$')
				i += 3
				continue
			}
			// Not an escape for _$, write the backslash and continue
			b.WriteByte(input[i])
			i++
			continue
		}

		// Look for "_$" or "_@"
		if i+1 < len(input) && input[i] == '_' && (input[i+1] == '$' || input[i+1] == '@') {
			// Parse variable path: letters, digits, '_', '.', '#'
			j := i + 2
			for j < len(input) {
				c := input[j]
				if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' || c == '.' || c == '#' {
					j++
					continue
				}
				break
			}
			// If only "_$" without name, treat as literal
			if j == i+2 {
				b.WriteByte(input[i])
				i++
				continue
			}
			key := input[i:j] // includes "_$" or "_@"

			// Check if field exists; only replace if it exists
			fieldPath := input[i+2 : j] // without prefix
			checkKeyList := common.StringToList(strings.TrimSpace(fieldPath))
			val, exist := GetCheckDataFromCache(cache, key, data, checkKeyList)

			if exist {
				b.WriteString(val)
			} else {
				// Field doesn't exist, keep the original placeholder
				b.WriteString(key)
			}
			i = j
			continue
		}
		// Normal char flow
		b.WriteByte(input[i])
		i++
	}
	return b.String()
}

func GetCheckDataFromCache(cache map[string]common.CheckCoreCache, checkKey string, data map[string]interface{}, checkKeyList []string) (res string, exist bool) {
	checkKey = normalizeDynamicRefKey(checkKey)
	checkKeyList = normalizeDynamicRefKeyList(checkKey, checkKeyList)
	tmpRes, ok := cache[checkKey]
	if ok {
		return tmpRes.Data, tmpRes.Exist
	} else {
		res, exist := common.GetCheckData(data, checkKeyList)
		typedRes, _ := common.GetCheckDataWithType(data, checkKeyList)
		cache[checkKey] = common.CheckCoreCache{
			Exist:     exist,
			Data:      res,
			TypedData: typedRes,
		}
		return res, exist
	}
}

// GetCheckDataWithTypeFromCache retrieves typed data from cache or fetches and caches it
func GetCheckDataWithTypeFromCache(cache map[string]common.CheckCoreCache, checkKey string, data map[string]interface{}, checkKeyList []string) (res interface{}, exist bool) {
	checkKey = normalizeDynamicRefKey(checkKey)
	checkKeyList = normalizeDynamicRefKeyList(checkKey, checkKeyList)
	tmpRes, ok := cache[checkKey]
	if ok {
		return tmpRes.TypedData, tmpRes.Exist
	} else {
		res, exist := common.GetCheckDataWithType(data, checkKeyList)
		strRes := ""
		if exist && res != nil {
			strRes = common.AnyToString(res)
		}
		cache[checkKey] = common.CheckCoreCache{
			Exist:     exist,
			Data:      strRes, // For backward compatibility
			TypedData: res,    // Original typed data
		}
		return res, exist
	}
}

func normalizeDynamicRefKey(checkKey string) string {
	if strings.HasPrefix(checkKey, SequenceCtxSymbol) {
		path := strings.TrimSpace(checkKey[SequenceCtxSymbolLen:])
		if path == "" {
			return FromRawSymbol + "#ctx"
		}
		return FromRawSymbol + "#ctx." + path
	}
	return checkKey
}

func normalizeDynamicRefKeyList(normalizedKey string, fallback []string) []string {
	if strings.HasPrefix(normalizedKey, FromRawSymbol+"#ctx") {
		return common.StringToList(strings.TrimSpace(normalizedKey[FromRawSymbolLen:]))
	}
	return fallback
}

func END(data string, ruleData string) (res bool, hitData string) {
	if ruleData == "" {
		return true, ruleData
	}

	if data == "" {
		return false, ""
	}

	return strings.HasSuffix(data, ruleData), ruleData
}

func START(data string, ruleData string) (res bool, hitData string) {
	if ruleData == "" {
		return true, ruleData
	}

	if data == "" {
		return false, ""
	}

	return strings.HasPrefix(data, ruleData), ruleData
}

func NEND(data string, ruleData string) (res bool, hitData string) {
	if ruleData == "" {
		return true, ruleData
	}

	if data == "" {
		return false, ""
	}

	return !strings.HasSuffix(data, ruleData), ruleData
}

func NSTART(data string, ruleData string) (res bool, hitData string) {
	if ruleData == "" {
		return true, ruleData
	}

	if data == "" {
		return false, ""
	}

	return !strings.HasPrefix(data, ruleData), ruleData
}

func INCL(data string, ruleData string) (res bool, hitData string) {
	if ruleData == "" {
		return true, ruleData
	}

	if data == "" {
		return false, ""
	}
	return strings.Contains(data, ruleData), ruleData
}

func NI(data string, ruleData string) (res bool, hitData string) {
	if data == "" {
		return true, ""
	}
	return !strings.Contains(data, ruleData), ruleData
}

func NCS_END(data string, ruleData string) (res bool, hitData string) {
	if ruleData == "" {
		return true, ruleData
	}

	if data == "" {
		return false, ""
	}

	return strings.HasSuffix(strings.ToLower(data), strings.ToLower(ruleData)), ruleData
}

func NCS_START(data string, ruleData string) (res bool, hitData string) {
	if ruleData == "" {
		return true, ruleData
	}

	if data == "" {
		return false, ""
	}

	return strings.HasPrefix(strings.ToLower(data), strings.ToLower(ruleData)), ruleData
}

func NCS_NEND(data string, ruleData string) (res bool, hitData string) {
	if ruleData == "" {
		return true, ruleData
	}

	if data == "" {
		return false, ""
	}

	return !strings.HasSuffix(strings.ToLower(data), strings.ToLower(ruleData)), ruleData
}

func NCS_NSTART(data string, ruleData string) (res bool, hitData string) {
	if ruleData == "" {
		return true, ruleData
	}

	if data == "" {
		return false, ""
	}

	return !strings.HasPrefix(strings.ToLower(data), strings.ToLower(ruleData)), ruleData
}

func NCS_INCL(data string, ruleData string) (res bool, hitData string) {
	if ruleData == "" {
		return true, ruleData
	}

	if data == "" {
		return false, ""
	}
	return strings.Contains(strings.ToLower(data), strings.ToLower(ruleData)), ruleData
}

func NCS_NI(data string, ruleData string) (res bool, hitData string) {
	if data == "" {
		return true, ""
	}
	return !strings.Contains(strings.ToLower(data), strings.ToLower(ruleData)), ruleData
}

func MT(data string, ruleData string) (res bool, hitData string) {
	ori_int, err := strconv.ParseFloat(data, 64)
	if err != nil {
		return false, ""
	}
	check_int, err := strconv.ParseFloat(ruleData, 64)
	if err != nil {
		return false, ""
	}

	if ori_int > check_int {
		return true, ruleData
	} else {
		return false, ""
	}
}

func LT(data string, ruleData string) (res bool, hitData string) {
	ori_int, err := strconv.ParseFloat(data, 64)
	if err != nil {
		return false, ""
	}
	check_int, err := strconv.ParseFloat(ruleData, 64)
	if err != nil {
		return false, ""
	}

	if ori_int < check_int {
		return true, ruleData
	} else {
		return false, ""
	}
}

func REGEX(data string, regexCompile *regexp.Regex) (res bool, hitData string) {
	start, end, tmp_res := regexCompile.Find(data)
	if tmp_res {
		return true, data[start:end]
	} else {
		return false, ""
	}
}

func ISNULL(data string, _ string) (res bool, hitData string) {
	if data == "" {
		return true, data
	} else {
		return false, ""
	}
}

func NOTNULL(data string, _ string) (res bool, hitData string) {
	if strings.TrimSpace(data) == "" {
		return false, ""
	} else {
		return true, data
	}
}

// isASCIIString reports whether every byte is ASCII. Fold-equality between two
// ASCII strings is exactly ASCII case folding.
func isASCIIString(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return false
		}
	}
	return true
}

// asciiLowerString folds A-Z to a-z. The caller must have checked isASCIIString.
func asciiLowerString(s string) string {
	for i := 0; i < len(s); i++ {
		if c := s[i]; c >= 'A' && c <= 'Z' {
			b := []byte(s)
			for j := i; j < len(b); j++ {
				if b[j] >= 'A' && b[j] <= 'Z' {
					b[j] += 'a' - 'A'
				}
			}
			return string(b)
		}
	}
	return s
}

func EQU(data string, ruleData string) (res bool, hitData string) {
	return strings.EqualFold(data, ruleData), data
}

func NEQ(data string, ruleData string) (res bool, hitData string) {
	return !strings.EqualFold(data, ruleData), ruleData
}

func NCS_EQU(data string, ruleData string) (res bool, hitData string) {
	return strings.EqualFold(data, ruleData), data
}

func NCS_NEQ(data string, ruleData string) (res bool, hitData string) {
	return !strings.EqualFold(data, ruleData), ruleData
}
