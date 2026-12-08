package api

import "testing"

func TestSampleFieldPathsDistinguishLiteralDotsFromNesting(t *testing.T) {
	fields := make(map[string]bool)
	extractKeysFromMap(map[string]interface{}{
		"user.email": "flat",
		"user": map[string]interface{}{
			"email": "nested",
		},
	}, "", fields)
	for _, path := range []string{`user\.email`, "user.email"} {
		if !fields[path] {
			t.Errorf("missing field path %q in %v", path, fields)
		}
	}
}
