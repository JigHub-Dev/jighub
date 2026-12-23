package api_test

import (
	"strings"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/store"
)

// Aplicar sugerencias y poner al día por la API: quien propuso o quien puede unir; un token sin el permiso y el agente de otro
// dueño reciben un no, y nada cambia.
func TestSugerenciasYPonerAlDiaPorLaAPI(t *testing.T) {
	a := newAutoAPI(t)
	comentar := a.token(t, a.diego, a.diego, authz.ProjectRead, authz.ProjectComment)
	if code, o, _ := a.send("POST", autoBase+"/1/comments", comentar, "{\"body\":\"```suggestion\\n# Guía de uso\\n```\",\"path\":\"docs/guia.md\",\"side\":\"new\",\"line\":1}"); code != 201 {
		t.Fatalf("sugerir: %d %v", code, o)
	}
	code, o, _, _ := a.get(autoBase+"/1/suggestions", a.betoTok)
	if code != 200 {
		t.Fatalf("listar: %d %v", code, o)
	}
	list := o["suggestions"].([]any)
	if len(list) != 1 {
		t.Fatalf("sugerencias: %v", o)
	}
	sg := list[0].(map[string]any)
	body := `{"version":1,"suggestions":[{"id":"` + sg["id"].(string) + `","rev":1}]}`

	solo := a.token(t, a.diego, a.diego, authz.ProjectRead)
	rita := a.lectora(t)
	_, ajeno := a.agenteDe(t, rita, "codex-rita", authz.ProjectRead, authz.ProjectComment, authz.ProjectPropose, authz.ProjectLand)
	for quien, token := range map[string]string{"sin permiso": solo, "de otro dueño": ajeno} {
		for _, ruta := range []struct{ path, body string }{
			{autoBase + "/1/suggestions", body},
			{autoBase + "/1/update", `{"version":1}`},
			{"/api/v1/projects/acme/abierto/changes/1/suggestions", body},
		} {
			if code, o, _ := a.send("POST", ruta.path, token, ruta.body); code != 403 {
				t.Errorf("%s, %s: %d %v", quien, ruta.path, code, o)
			}
		}
	}
	if pr := a.pr(a.pub); pr.Rev != 1 {
		t.Fatalf("la propuesta cambió: versión %d", pr.Rev)
	}
	// Con la revisión del comentario que no es, no se aplica.
	if code, o, _ := a.send("POST", autoBase+"/1/suggestions", a.betoTok, strings.Replace(body, `"rev":1`, `"rev":9`, 1)); code != 422 {
		t.Fatalf("otra revisión: %d %v", code, o)
	}
	code, o, _ = a.send("POST", autoBase+"/1/suggestions", a.betoTok, body)
	if code != 200 || o["version"] != float64(2) {
		t.Fatalf("aplicar: %d %v", code, o)
	}
}

// lectora es una persona de la organización que solo lee.
func (a *autoAPI) lectora(t *testing.T) store.User {
	t.Helper()
	u, err := a.q.CreateUser(t.Context(), store.CreateUserParams{Handle: "rita", DisplayName: "Rita"})
	if err != nil {
		t.Fatal(err)
	}
	if err := a.q.UpsertOrgMember(t.Context(), store.UpsertOrgMemberParams{OrgID: a.org.ID, UserID: u.ID, Role: "reader"}); err != nil {
		t.Fatal(err)
	}
	return u
}
