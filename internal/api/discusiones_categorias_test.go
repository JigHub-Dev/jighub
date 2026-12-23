package api_test

import (
	"context"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/store"
)

// Las categorías las lleva quien mantiene el proyecto, persona o agente; sin el permiso en el token o sin el rol de quien
// responde, no.
func TestAPICategoriasDeDiscusion(t *testing.T) {
	f := setup(t)
	f.withIssues()
	f.withCommunity()
	ctx := context.Background()
	if err := f.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: f.org.ID, ProjectID: f.pub.ID, UserID: &f.ana.ID, Role: "maintainer"}); err != nil {
		t.Fatal(err)
	}
	if err := f.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: f.org.ID, ProjectID: f.pub.ID, UserID: &f.bot.ID, Role: "maintainer"}); err != nil {
		t.Fatal(err)
	}
	base := "/api/v1/projects/acme/abierto/discussion-categories"
	bot := f.token(t, f.bot, f.ana, authz.ProjectRead, authz.ProjectSettings)
	sin := f.token(t, f.bot, f.ana, authz.ProjectRead, authz.ProjectComment)
	other := f.token(t, f.beto, f.beto, authz.ProjectRead, authz.ProjectSettings)

	pide := func(want int, method, path, tok, body string) map[string]any {
		t.Helper()
		code, obj, _ := f.send(method, base+path, tok, body)
		if code != want {
			t.Fatalf("%s %s: %d %v, esperaba %d", method, path, code, obj, want)
		}
		return obj
	}
	const nueva = `{"name":"Diseño","kind":"general"}`
	for _, tok := range []string{sin, other, f.otroAgente(t)} {
		pide(403, "POST", "", tok, nueva)
		pide(403, "PATCH", "/ideas", tok, `{"archived":true}`)
		pide(403, "DELETE", "/ideas", tok, "")
	}
	slug, _ := pide(201, "POST", "", bot, nueva)["slug"].(string)
	if got := pide(200, "PATCH", "/"+slug, bot, `{"name":"Diseño y marca"}`); got["name"] != "Diseño y marca" {
		t.Fatalf("editar: %v", got)
	}
	pide(422, "PATCH", "/"+slug, bot, `{"name":"x","archived":true}`)
	pide(200, "PATCH", "/"+slug, bot, `{"move":"up"}`)
	if got := pide(200, "PATCH", "/"+slug, bot, `{"archived":true}`); got["archived"] != true {
		t.Fatalf("archivar: %v", got)
	}
	pide(200, "PATCH", "/"+slug, bot, `{"archived":false}`)
	pide(422, "DELETE", "/general", bot, "") // de origen: se archiva
	pide(204, "DELETE", "/"+slug, bot, "")
	pide(404, "DELETE", "/"+slug, bot, "")

	var n int
	if err := f.pool.QueryRow(ctx, `SELECT count(*) FROM audit_events WHERE action = 'project.discussion.category' AND actor_id = $1 AND actor_kind = 'agent'`, f.bot.ID).Scan(&n); err != nil || n != 6 {
		t.Fatalf("auditoría del agente: %d %v", n, err)
	}
}

// El formato encuesta se crea por la API y sus discusiones piden opciones.
func TestAPICategoriaDeEncuesta(t *testing.T) {
	f := setup(t)
	f.withIssues()
	f.withCommunity()
	ctx := context.Background()
	if err := f.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: f.org.ID, ProjectID: f.pub.ID, UserID: &f.ana.ID, Role: "maintainer"}); err != nil {
		t.Fatal(err)
	}
	base := "/api/v1/projects/acme/abierto"
	tok := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectSettings, authz.ProjectComment)
	code, obj, _ := f.send("POST", base+"/discussion-categories", tok, `{"name":"Votaciones","kind":"encuesta"}`)
	if code != 201 || obj["kind"] != "encuesta" {
		t.Fatalf("crear: %d %v", code, obj)
	}
	slug, _ := obj["slug"].(string)
	if code, obj, _ = f.send("POST", base+"/discussions", tok, `{"category":"`+slug+`","title":"Sin opciones","body":"texto"}`); code != 422 {
		t.Fatalf("sin opciones: %d %v", code, obj)
	}
	if code, obj, _ = f.send("POST", base+"/discussions", tok, `{"category":"`+slug+`","title":"Con opciones","body":"texto","poll_options":["Sí","No"]}`); code != 201 {
		t.Fatalf("con opciones: %d %v", code, obj)
	}
}
