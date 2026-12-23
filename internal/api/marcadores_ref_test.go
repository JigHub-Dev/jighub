package api_test

import (
	"fmt"
	"sync"
	"testing"

	"jighub/internal/authz"
)

func TestMarkerAsRef(t *testing.T) {
	f := setup(t)
	f.withReleases(t)
	var mu sync.Mutex
	var seen []string
	f.withToolsJig(t, func(op string, args map[string]any) (any, string) {
		if op == "tree" {
			mu.Lock()
			seen = append(seen, fmt.Sprint(args["tx"]))
			mu.Unlock()
		}
		return jigHandler(op, args)
	})
	base := "/api/v1/projects/acme/abierto"
	maint := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectLand)
	if code, o, _ := f.send("POST", base+"/markers", maint, `{"name":"estable","kind":"moving","tx":2,"reason":"la buena"}`); code != 201 {
		t.Fatalf("marcador: %d %v", code, o)
	}
	f.get(base+"/tree?ref=@estable", "")
	mu.Lock()
	defer mu.Unlock()
	if len(seen) == 0 || seen[len(seen)-1] != "2" {
		t.Fatalf("el árbol en @estable: %v", seen)
	}
	if code, _, _, _ := f.get(base+"/tree?ref=no-existe", ""); code != 404 {
		t.Fatalf("un marcador que no existe: %d", code)
	}
}
