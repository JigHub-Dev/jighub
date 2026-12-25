package api_test

import (
	"testing"

	"jighub/internal/authz"
)

// Lo que se propone lo lee quien ve la propuesta: una clave se detiene al abrirla y al subir otra versión, como al escribir.
func TestUnaPropuestaConUnaClaveSeDetiene(t *testing.T) {
	// El revisor viene apagado: solo frena lo que el proyecto tiene escrito en jig.toml, y eso lo cuenta jig.
	f := conPropuestas(t, fakeJigd(t, func(op string, _ map[string]any) (any, string) {
		if op == "project_info" {
			return map[string]any{"scan": conReglas}, ""
		}
		return nil, "NotFound"
	}))
	tok := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectPropose)
	const base = "/api/v1/projects/acme/abierto/proposals"
	for name, body := range map[string]string{
		"archivo": `{"title":"x","files":[{"path":"secrets.json","content":"{}"}]}`,
		"parche":  `{"title":"x","base_tx":1,"patch":"--- /dev/null\n+++ b/a.txt\n@@ -0,0 +1 @@\n+` + "AKIA" + "Q7RXM2PL9KD4WZTN" + `\n"}`,
	} {
		if code, o, _ := f.send("POST", base, tok, body); code != 422 || errCode(o) != "possible_secret" {
			t.Errorf("%s: %d %v", name, code, o)
		}
	}
	code, o, _ := f.send("POST", base, tok, `{"title":"Una guía","files":[{"path":"docs/guia.md","content":"# Guía\n"}]}`)
	if code != 201 {
		t.Fatalf("abrir: %d %v", code, o)
	}
	if code, o, _ := f.send("POST", base+"/1/versions", tok, `{"version":1,"files":[{"path":"secrets.json","content":"{}"}]}`); code != 422 || errCode(o) != "possible_secret" {
		t.Errorf("versión: %d %v", code, o)
	}
	if code, o, _ := f.send("POST", base+"/1/versions", tok, `{"version":1,"allow_secrets":["secrets.json"],"files":[{"path":"secrets.json","content":"{}"}]}`); code != 200 {
		t.Errorf("confirmada: %d %v", code, o)
	}
}
