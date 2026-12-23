package api_test

import (
	"sync"
	"testing"
)

func TestVerificationOtherTrunk(t *testing.T) {
	f := setup(t)
	var mu sync.Mutex
	var seen any
	f.withToolsJig(t, func(op string, args map[string]any) (any, string) {
		if op == "verify_status" {
			mu.Lock()
			seen = args["trunk"]
			mu.Unlock()
			return map[string]any{"enabled": true, "tip": 2}, ""
		}
		return jigHandler(op, args)
	})
	code, o, _, _ := f.get("/api/v1/projects/acme/abierto/verification?trunk=v1", "")
	mu.Lock()
	defer mu.Unlock()
	if code != 200 || seen != "v1" || o["tip"] != float64(2) {
		t.Fatalf("%d %v %v", code, seen, o)
	}
}
