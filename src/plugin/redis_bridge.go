package plugin

import (
	"fmt"
	"reflect"
	"sort"
	"strings"

	"github.com/traefik/yaegi/v2/vm"
)

func redisSymbols() map[string]reflect.Value {
	return map[string]reflect.Value{
		"Get": reflect.ValueOf(func(scope, key string) (string, error) {
			scopedKey, err := scopedRedisKey(scope, key)
			if err != nil {
				return "", err
			}
			return pluginRedisGet(scopedKey)
		}),
		"Set": reflect.ValueOf(func(scope, key string, value interface{}, expiration int) (string, error) {
			scopedKey, err := scopedRedisKey(scope, key)
			if err != nil {
				return "", err
			}
			return pluginRedisSet(scopedKey, value, expiration)
		}),
		"SetNX": reflect.ValueOf(func(scope, key string, value interface{}, expiration int) (bool, error) {
			scopedKey, err := scopedRedisKey(scope, key)
			if err != nil {
				return false, err
			}
			return pluginRedisSetNX(scopedKey, value, expiration)
		}),
		"Incr": reflect.ValueOf(func(scope, key string) (int64, error) {
			scopedKey, err := scopedRedisKey(scope, key)
			if err != nil {
				return 0, err
			}
			return pluginRedisIncrBy(scopedKey, 1)
		}),
		"IncrBy": reflect.ValueOf(func(scope, key string, value int64) (int64, error) {
			scopedKey, err := scopedRedisKey(scope, key)
			if err != nil {
				return 0, err
			}
			return pluginRedisIncrBy(scopedKey, value)
		}),
		"Del": reflect.ValueOf(func(scope, key string) error {
			scopedKey, err := scopedRedisKey(scope, key)
			if err != nil {
				return err
			}
			return pluginRedisDel(scopedKey)
		}),
		"Expire": reflect.ValueOf(func(scope, key string, expiration int) error {
			scopedKey, err := scopedRedisKey(scope, key)
			if err != nil {
				return err
			}
			return pluginRedisExpire(scopedKey, expiration)
		}),
		"HSet": reflect.ValueOf(func(scope, key string, field string, value interface{}) error {
			scopedKey, err := scopedRedisKey(scope, key)
			if err != nil {
				return err
			}
			return pluginRedisHSet(scopedKey, field, value)
		}),
		"HGet": reflect.ValueOf(func(scope, key string, field string) (string, error) {
			scopedKey, err := scopedRedisKey(scope, key)
			if err != nil {
				return "", err
			}
			return pluginRedisHGet(scopedKey, field)
		}),
		"HGetAll": reflect.ValueOf(func(scope, key string) (map[string]string, error) {
			scopedKey, err := scopedRedisKey(scope, key)
			if err != nil {
				return nil, err
			}
			return pluginRedisHGetAll(scopedKey)
		}),
		"HDel": reflect.ValueOf(func(scope, key string, field string) error {
			scopedKey, err := scopedRedisKey(scope, key)
			if err != nil {
				return err
			}
			return pluginRedisHDel(scopedKey, field)
		}),
		"LPush": reflect.ValueOf(func(scope, key string, value interface{}, maxLen int64) error {
			scopedKey, err := scopedRedisKey(scope, key)
			if err != nil {
				return err
			}
			return pluginRedisLPush(scopedKey, value, maxLen)
		}),
		"LRange": reflect.ValueOf(func(scope, key string, start int64, stop int64) ([]string, error) {
			scopedKey, err := scopedRedisKey(scope, key)
			if err != nil {
				return nil, err
			}
			return pluginRedisLRange(scopedKey, start, stop)
		}),
		"SAdd": reflect.ValueOf(func(scope, key string, member interface{}) (int64, error) {
			scopedKey, err := scopedRedisKey(scope, key)
			if err != nil {
				return 0, err
			}
			return pluginRedisSAdd(scopedKey, member)
		}),
		"SRem": reflect.ValueOf(func(scope, key string, member interface{}) (int64, error) {
			scopedKey, err := scopedRedisKey(scope, key)
			if err != nil {
				return 0, err
			}
			return pluginRedisSRem(scopedKey, member)
		}),
		"SMembers": reflect.ValueOf(func(scope, key string) ([]string, error) {
			scopedKey, err := scopedRedisKey(scope, key)
			if err != nil {
				return nil, err
			}
			return pluginRedisSMembers(scopedKey)
		}),
		"ZAdd": reflect.ValueOf(func(scope, key string, score float64, member interface{}) (int64, error) {
			scopedKey, err := scopedRedisKey(scope, key)
			if err != nil {
				return 0, err
			}
			return pluginRedisZAdd(scopedKey, score, member)
		}),
		"ZRevRange": reflect.ValueOf(func(scope, key string, start int64, stop int64) ([]string, error) {
			scopedKey, err := scopedRedisKey(scope, key)
			if err != nil {
				return nil, err
			}
			return pluginRedisZRevRange(scopedKey, start, stop)
		}),
		"ZRemRangeByRank": reflect.ValueOf(func(scope, key string, start int64, stop int64) (int64, error) {
			scopedKey, err := scopedRedisKey(scope, key)
			if err != nil {
				return 0, err
			}
			return pluginRedisZRemRangeByRank(scopedKey, start, stop)
		}),
		"ZRemRangeByScore": reflect.ValueOf(func(scope, key string, min string, max string) (int64, error) {
			scopedKey, err := scopedRedisKey(scope, key)
			if err != nil {
				return 0, err
			}
			return pluginRedisZRemRangeByScore(scopedKey, min, max)
		}),
	}
}

func scopedRedisKey(scope, key string) (string, error) {
	if scope == "" {
		return "", fmt.Errorf("plugin redis key namespace requires plugin name")
	}
	if key == "" {
		return "", fmt.Errorf("plugin redis key cannot be empty")
	}
	return "plugin:" + scope + ":" + key, nil
}

// Yaegi v2 registers native symbols process-wide. Keep this table immutable:
// the interpreted redis package supplies its own namespace, even during init.
// Plugins cannot import the internal package directly (inspectPluginCode).
var bridgeSource, redisSource, redisDecls string

func init() {
	funcs := redisSymbols()
	vm.RegisterNativePackage(&vm.Package{Path: redisBridgePath, Funcs: funcs})
	bridgeSource = "package bridge\n"
	redisSource = fmt.Sprintf("package redis\nimport %q\n", redisBridgePath)
	redisDecls = "package redis\n"
	// Derive both sides of the bridge from the same typed functions.
	names := make([]string, 0, len(funcs))
	for name := range funcs {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		t := funcs[name].Type()
		var args, params, results []string
		for i := 1; i < t.NumIn(); i++ {
			arg := fmt.Sprintf("a%d", i)
			args = append(args, arg)
			params = append(params, arg+" "+t.In(i).String())
		}
		for i := 0; i < t.NumOut(); i++ {
			results = append(results, t.Out(i).String())
		}
		sig := name + "(" + strings.Join(params, ",") + ") (" + strings.Join(results, ",") + ")"
		redisDecls += "func " + sig + "\n"
		redisSource += "func " + sig + " { return bridge." + name + "(namespace," + strings.Join(args, ",") + ") }\n"
		bridgeSource += "func " + name + "(scope string," + strings.Join(params, ",") + ") (" + strings.Join(results, ",") + ") {panic(\"missing Redis bridge\")}\n"
	}
}
