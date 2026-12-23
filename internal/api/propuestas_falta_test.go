package api_test

import (
	"testing"

	"jighub/internal/authz"
)

// La lista sale por la API según los permisos de quien pregunta, y quien no puede leer el proyecto no se entera.
func TestFaltaParaUnirPorLaAPI(t *testing.T) {
	a := newAutoAPI(t)
	merger := func(token string) (bool, string) {
		t.Helper()
		code, o, _, _ := a.get(autoBase+"/1/missing", token)
		if code != 200 || o["state"] != "open" {
			t.Fatalf("lista: %d %v", code, o)
		}
		items, _ := o["items"].([]any)
		for _, x := range items {
			if n, _ := x.(map[string]any); n["key"] == "merger" {
				return o["ready"] == true, n["state"].(string)
			}
		}
		t.Fatalf("sin el punto de quién une: %v", o)
		return false, ""
	}
	if _, state := merger(a.landTok); state != "done" {
		t.Fatalf("quien puede unir: %s", state)
	}
	reader := a.token(t, a.beto, a.beto, authz.ProjectRead)
	if ready, state := merger(reader); ready || state != "missing" {
		t.Fatalf("un token de solo leer: %v %s", ready, state)
	}
	if code, o, _, _ := a.get("/api/v1/projects/acme/no-existe/proposals/1/missing", reader); code != 404 {
		t.Fatalf("sin proyecto: %d %v", code, o)
	}
}
