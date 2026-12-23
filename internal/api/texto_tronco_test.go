package api_test

import (
	"sync"
	"testing"
)

func TestTextHistoryOtherTrunk(t *testing.T) {
	f := setup(t)
	var mu sync.Mutex
	seen := map[any]bool{}
	f.withToolsJig(t, func(op string, args map[string]any) (any, string) {
		if op == "log" {
			mu.Lock()
			seen[args["trunk"]] = true
			mu.Unlock()
			return map[string]any{"project": "abierto", "tip": 2, "records": []any{}}, ""
		}
		return jigHandler(op, args)
	})
	code, o, _, _ := f.get("/api/v1/projects/acme/abierto/text-history?q=hola&trunk=v1", "")
	mu.Lock()
	defer mu.Unlock()
	if code != 200 || o["tx"] != float64(2) || !seen["v1"] || seen[nil] {
		t.Fatalf("en v1: %d %v %v", code, o, seen)
	}
}
