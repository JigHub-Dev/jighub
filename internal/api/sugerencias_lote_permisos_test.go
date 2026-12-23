package api_test

import (
	"strings"
	"testing"

	"jighub/internal/authz"
)

func TestAplicarSugerenciasSinPermiso(t *testing.T) {
	f := conPropuestas(t)
	ana := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectPropose, authz.ProjectComment, authz.ProjectLand)
	const priv, pub = "/api/v1/projects/acme/cerrado", "/api/v1/projects/acme/abierto"
	if code, o, _ := f.send("POST", priv+"/proposals", ana, `{"title":"Una","files":[{"path":"docs/g.md","content":"uno\n"}]}`); code != 201 {
		t.Fatalf("proponer: %d %v", code, o)
	}
	body := `{"body":"` + "```" + `suggestion\nsecreto-sugerido\n` + "```" + `","path":"docs/g.md","side":"new","line":1}`
	if code, o, _ := f.send("POST", priv+"/proposals/1/comments", ana, body); code != 201 {
		t.Fatalf("comentar: %d %v", code, o)
	}
	list, change := priv+"/proposals/1/suggestions", priv+"/changes/1/suggestions"
	code, o, _ := f.send("GET", list, ana, "")
	got, _ := o["suggestions"].([]any)
	if code != 200 || len(got) != 1 {
		t.Fatalf("lista: %d %v", code, o)
	}
	id := got[0].(map[string]any)["id"].(string)
	pick := `{"version":1,"suggestions":[{"id":"` + id + `","rev":1}]}`

	// nada intenta leer (si want es 404) y aplicar en la propuesta y sobre un cambio.
	nada := func(who, token string, want int) {
		t.Helper()
		for _, path := range []string{list, change} {
			if code, o, _ := f.send("POST", path, token, pick); code != want {
				t.Errorf("%s, POST %s: %d %v", who, path, code, o)
			}
			if want != 403 && want != 401 {
				if code, raw := f.crudo(path, token); code != want || strings.Contains(raw, "secreto-sugerido") {
					t.Errorf("%s, GET %s: %d %s", who, path, code, raw)
				}
			}
		}
	}
	nada("sin token", "", 401)
	nada("de otra persona sin acceso", f.token(t, f.beto, f.beto, authz.ProjectRead, authz.ProjectPropose, authz.ProjectLand), 404)
	nada("agente de otro proyecto", f.botEnAbierto(t, authz.ProjectRead, authz.ProjectPropose, authz.ProjectLand), 404)

	f.projectRole(t, f.priv, f.beto, "reader")
	nada("lector", f.token(t, f.beto, f.beto, authz.ProjectRead, authz.ProjectPropose, authz.ProjectLand), 403)

	// Vio la lista con acceso y lo perdió antes de aplicar.
	f.projectRole(t, f.priv, f.beto, "contributor")
	beto := f.token(t, f.beto, f.beto, authz.ProjectRead, authz.ProjectPropose, authz.ProjectLand)
	call := f.mcpReal(t, beto)
	if out, failed := call("list_suggestions", map[string]any{"project": "acme/cerrado", "proposal": 1}); failed || !strings.Contains(out, "secreto-sugerido") {
		t.Fatalf("con acceso: %s", out)
	}
	f.sinRoles(t, f.beto.ID)
	nada("quien perdió el acceso", beto, 404)
	picks := []map[string]any{{"id": id, "rev": 1}}
	for tool, args := range map[string]map[string]any{
		"list_suggestions":  {"project": "acme/cerrado", "proposal": 1},
		"apply_suggestions": {"project": "acme/cerrado", "proposal": 1, "version": 1, "suggestions": picks},
	} {
		if out, failed := call(tool, args); !failed || strings.Contains(out, "secreto-sugerido") {
			t.Errorf("MCP %s: %s", tool, out)
		}
	}

	// El identificador de la sugerencia no sirve desde otro proyecto, ni dice qué proponía.
	if code, o, _ := f.send("POST", pub+"/proposals", beto, `{"title":"Otra","files":[{"path":"docs/g.md","content":"uno\n"}]}`); code != 201 {
		t.Fatalf("proponer en el público: %d %v", code, o)
	}
	for _, path := range []string{pub + "/proposals/1/suggestions", pub + "/changes/1/suggestions"} {
		if code, o, _ := f.send("POST", path, beto, pick); code < 400 {
			t.Errorf("%s aplicó una sugerencia de otro proyecto: %d %v", path, code, o)
		}
	}
	for _, path := range []string{list, pub + "/proposals/1"} {
		if _, raw := f.crudo(path, ana); strings.Contains(raw, `"version":2`) {
			t.Errorf("%s: se aplicó: %s", path, raw)
		}
	}
}
