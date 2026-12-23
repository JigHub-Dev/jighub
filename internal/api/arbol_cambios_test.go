package api_test

import (
	"testing"
)

func TestArbolConUltimosCambios(t *testing.T) {
	f := setup(t)
	f.withTools(t)
	f.seedTrunk(t, f.pub, 3)
	base := "/api/v1/projects/acme/abierto"

	// Sin pedirlo, las entradas no traen el cambio.
	code, obj, _, _ := f.get(base+"/tree", "")
	if code != 200 {
		t.Fatalf("tree: %d %v", code, obj)
	}
	if e := obj["entries"].([]any)[0].(map[string]any); e["last_change"] != nil {
		t.Fatalf("sin changes no va: %v", e)
	}
	code, obj, _, _ = f.get(base+"/tree?changes=true", "")
	if code != 200 {
		t.Fatalf("tree con cambios: %d %v", code, obj)
	}
	// El jigd falso dice que main.go lo tocó el @2.
	c, _ := obj["entries"].([]any)[0].(map[string]any)["last_change"].(map[string]any)
	if c == nil || c["tx"] != float64(2) || c["agent"] != "otro" || c["motive"] != "cambio" {
		t.Fatalf("último cambio: %v", obj)
	}
	if code, obj, _, _ := f.get(base+"/tree?changes=true&trunk=v1", ""); code != 422 || errCode(obj) != "invalid" {
		t.Fatalf("en otro tronco: %d %v", code, obj)
	}
	if code, _, _, _ := f.get("/api/v1/projects/acme/cerrado/tree?changes=true", ""); code != 404 {
		t.Fatalf("anónimo en privado: %d", code)
	}
}
