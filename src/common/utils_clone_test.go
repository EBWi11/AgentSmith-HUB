package common

import "testing"

func TestCloneMapReturnsWritableCopy(t *testing.T) {
	empty := CloneMap(map[string]bool(nil))
	if empty == nil {
		t.Fatal("cloning a nil map must return a writable map")
	}
	empty["new"] = true

	original := map[string]bool{"keep": true}
	cloned := CloneMap(original)
	if !cloned["keep"] {
		t.Fatalf("clone is missing the original entry: %v", cloned)
	}
	delete(cloned, "keep")
	cloned["new"] = true
	if len(original) != 1 || !original["keep"] {
		t.Fatalf("changing the clone changed the original: %v", original)
	}
}

func TestMapDeepCopyIsolatesNestedContainers(t *testing.T) {
	item := map[string]interface{}{"value": "original"}
	items := []interface{}{item, "original"}
	fields := map[string]interface{}{"items": items}
	original := map[string]interface{}{
		"fields":    fields,
		"nil_map":   map[string]interface{}(nil),
		"nil_slice": []interface{}(nil),
		"scalar":    "original",
	}

	cloned := MapDeepCopy(original)
	clonedFields := cloned["fields"].(map[string]interface{})
	clonedItems := clonedFields["items"].([]interface{})
	clonedItems[0].(map[string]interface{})["value"] = "changed"
	clonedItems[1] = "changed"
	clonedFields["added"] = true
	cloned["scalar"] = "changed"
	if item["value"] != "original" || items[1] != "original" || len(fields) != 1 || original["scalar"] != "original" {
		t.Fatalf("changing the deep copy changed the original: %v", original)
	}
	if cloned["nil_map"].(map[string]interface{}) == nil || cloned["nil_slice"].([]interface{}) == nil {
		t.Fatalf("deep copy must preserve the conversion of typed nil containers to empty containers: %v", cloned)
	}
}
