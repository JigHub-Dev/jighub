package api_test

import (
	"net/http"
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
)

// Quien no puede escribir ni proponer no restaura, y no sale ningún `land`.
func TestRestoreAPIPermisos(t *testing.T) {
	f := setup(t)
	var sent []map[string]any
	f.a.SetTools(api.Tools{JD: commitJig(t, &sent)})
	const url, body = "/api/v1/projects/acme/cerrado/restore", `{"path":"README.md","tx":3}`

	if code, _, _ := f.send("POST", url, "", body); code != http.StatusUnauthorized {
		t.Fatalf("sin token: %d", code)
	}
	reader := f.token(t, f.ana, f.ana, authz.ProjectRead)
	if code, o, _ := f.send("POST", url, reader, body); code != http.StatusForbidden || errCode(o) != "forbidden" {
		t.Fatalf("token de solo lectura: %d %v", code, o)
	}
	tok := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectLand)
	if code, o, _ := f.send("POST", url, tok, `{"path":"README.md","tx":99}`); code != http.StatusNotFound {
		t.Fatalf("un @N que no existe: %d %v", code, o)
	}
	if len(sent) != 0 {
		t.Fatalf("no debía entrar nada: %v", sent)
	}
}
