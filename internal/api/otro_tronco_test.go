package api_test

import (
	"strings"
	"sync"
	"testing"
)

func TestReadOtherTrunk(t *testing.T) {
	f := setup(t)
	var mu sync.Mutex
	asked := map[string]any{}
	f.withToolsJig(t, func(op string, args map[string]any) (any, string) {
		mu.Lock()
		asked[op] = args["trunk"]
		mu.Unlock()
		return jigHandler(op, args)
	})
	base := "/api/v1/projects/acme/abierto"
	for op, path := range map[string]string{"show": "/changes/2", "tree": "/tree", "cat": "/file?path=main.go", "blame": "/blame?path=main.go"} {
		sep := "?"
		if strings.Contains(path, "?") {
			sep = "&"
		}
		code, obj, _, _ := f.get(base+path+sep+"trunk=v1", "")
		mu.Lock()
		got := asked[op]
		delete(asked, op)
		mu.Unlock()
		if code != 200 || got != "v1" {
			t.Fatalf("%s en v1: %d, jig recibió %v: %v", path, code, got, obj)
		}
		if op == "show" && (obj["trunk"] != "v1" || !strings.HasSuffix(obj["url"].(string), "/comparar/v1@1..2")) {
			t.Fatalf("ficha de v1: %v", obj)
		}
	}
	// `principal` dicho expresamente es como no decir nada.
	if code, obj, _, _ := f.get(base+"/changes/2?trunk=principal", ""); code != 200 || obj["trunk"] != nil {
		t.Fatalf("principal: %d %v", code, obj)
	}
	if code, obj, _, _ := f.get(base+"/blame?path=main.go&trunk=v1&skip_formatting=true", ""); code != 400 {
		t.Fatalf("solo formato fuera de principal: %d %v", code, obj)
	}
}
