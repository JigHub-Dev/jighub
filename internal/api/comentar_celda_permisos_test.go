package api_test

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"

	"jighub/internal/authz"
)

// botEnAbierto es un token del agente de ana limitado al proyecto público.
func (f *fixture) botEnAbierto(t *testing.T, perms ...authz.Action) string {
	t.Helper()
	raw, _, err := f.tok.Create(context.Background(), f.caller(f.ana), tokensIn(f.bot, f.pub.ID, perms...))
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func (f *fixture) sinRoles(t *testing.T, user any) {
	t.Helper()
	if _, err := f.pool.Exec(context.Background(), `DELETE FROM project_roles WHERE user_id = $1`, user); err != nil {
		t.Fatal(err)
	}
}

func TestComentarCeldaSinPermiso(t *testing.T) {
	f := conPropuestas(t)
	ana := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectPropose, authz.ProjectComment)
	const base = "/api/v1/projects/acme/cerrado"
	if code, o, _ := f.send("POST", base+"/proposals", ana, `{"title":"Datos","files":[{"path":"docs/t.csv","content":"id,nombre\n1,pan-reservado\n"}]}`); code != 201 {
		t.Fatalf("proponer: %d %v", code, o)
	}
	const cell = `{"body":"x","path":"docs/t.csv","side":"new","cell":1}`
	prop, change := base+"/proposals/1/comments", base+"/changes/1/comments"
	// El control: quien puede, comenta la fila.
	if code, o, _ := f.send("POST", prop, ana, cell); code != 201 {
		t.Fatalf("comentar: %d %v", code, o)
	}

	nada := func(who, token string, want int) {
		t.Helper()
		for _, path := range []string{prop, change} {
			code, o, _ := f.send("POST", path, token, cell)
			if code != want {
				t.Errorf("%s, %s: %d %v", who, path, code, o)
			}
		}
	}
	nada("sin token", "", 401)
	nada("de otra persona sin acceso", f.token(t, f.beto, f.beto, authz.ProjectRead, authz.ProjectComment), 404)
	nada("agente de otro proyecto", f.botEnAbierto(t, authz.ProjectRead, authz.ProjectComment), 404)

	f.projectRole(t, f.priv, f.beto, "reader")
	nada("token que solo lee", f.token(t, f.beto, f.beto, authz.ProjectRead), 403)

	beto := f.token(t, f.beto, f.beto, authz.ProjectRead, authz.ProjectComment)
	if code, o, _ := f.send("POST", prop, beto, cell); code != 201 {
		t.Fatalf("lector con project.comment: %d %v", code, o)
	}
	call := f.mcpReal(t, beto)
	f.sinRoles(t, f.beto.ID)
	nada("quien perdió el acceso", beto, 404)
	if code, o := f.crudo(prop, beto); code != 404 || strings.Contains(o, "pan-reservado") {
		t.Errorf("leer tras perder el acceso: %d %s", code, o)
	}
	for _, args := range []map[string]any{
		{"project": "acme/cerrado", "body": "colado", "proposal": 1, "path": "docs/t.csv", "cell": 1},
		{"project": "acme/cerrado", "body": "colado", "change": 1, "path": "docs/t.csv", "cell": 1},
	} {
		if out, failed := call("comment_cell", args); !failed || strings.Contains(out, "pan-reservado") {
			t.Errorf("MCP comment_cell %v: %s", args, out)
		}
	}
	if _, raw := f.crudo(prop, ana); strings.Contains(raw, "colado") {
		t.Errorf("entró un comentario: %s", raw)
	}
}

// crudo es un GET que devuelve el cuerpo tal cual, para mirar que no se escapa nada.
func (f *fixture) crudo(path, token string) (int, string) {
	req := httptest.NewRequest("GET", path, nil)
	req.RemoteAddr = "198.51.100.3:5555"
	req.Header.Set("Authorization", "Bearer "+token)
	w := httptest.NewRecorder()
	f.h.ServeHTTP(w, req)
	return w.Code, w.Body.String()
}
