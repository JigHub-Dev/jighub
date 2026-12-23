package api_test

import (
	"strings"
	"testing"

	"jighub/internal/authz"
)

// Encadenadas por la API: `on` al crear, `chain` al leer, unir fuera de orden no, y quien no puede leer el proyecto ni se entera.
func TestPropuestaEncadenadaPorLaAPI(t *testing.T) {
	a := newAutoAPI(t)
	body := `{"title":"Encima","on":1,"files":[{"path":"docs/otra.md","content":"# Otra\n"}]}`
	code, o, _ := a.send("POST", autoBase, a.betoTok, body)
	if code != 201 || o["on"] != float64(1) || o["files"] != float64(1) {
		t.Fatalf("encadenar: %d %v", code, o)
	}
	code, o, _, _ = a.get(autoBase+"/2", a.betoTok)
	chain, _ := o["chain"].(map[string]any)
	if code != 200 || chain == nil || chain["waiting"] != true {
		t.Fatalf("leer la cadena: %d %v", code, o)
	}
	code, o, _ = a.send("POST", autoBase+"/2/merge", a.landTok, `{"version":1}`)
	if code != 422 || !strings.Contains(o["error"].(map[string]any)["message"].(string), "primero tiene que entrar #1") {
		t.Fatalf("fuera de orden: %d %v", code, o)
	}
	if code, o, _ = a.send("POST", autoBase+"/2/unstack", a.betoTok, `{"version":1}`); code != 422 {
		t.Fatalf("quitar con la de abajo abierta: %d %v", code, o)
	}
	_, agente := a.agenteDe(t, a.lectora(t), "codex-rita", authz.ProjectRead, authz.ProjectPropose, authz.ProjectLand)
	if code, o, _ = a.send("POST", autoBase+"/2/unstack", agente, `{"version":1}`); code != 403 {
		t.Fatalf("agente de otro dueño: %d %v", code, o)
	}
	ajeno := a.token(t, a.beto, a.beto, authz.ProjectRead, authz.ProjectPropose)
	if code, o, _ = a.send("POST", "/api/v1/projects/acme/no-existe/proposals", ajeno, body); code != 404 {
		t.Fatalf("sin poder leer: %d %v", code, o)
	}
	if code, o, _ = a.send("POST", autoBase+"/1/versions", a.betoTok, `{"version":1,"on":2,"files":[{"path":"docs/guia.md","content":"x\n"}]}`); code != 422 {
		t.Fatalf("on en una versión: %d %v", code, o)
	}
}
