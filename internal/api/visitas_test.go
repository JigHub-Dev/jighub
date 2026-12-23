package api_test

import (
	"context"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/store"
)

// Lo nuevo desde la última visita cuenta lo de otros y deja de contarlo al darlo por visto.
func TestNovedadesDesdeLaUltimaVisita(t *testing.T) {
	f := setup(t)
	f.withIssues()
	ctx := context.Background()
	for _, u := range []store.User{f.ana, f.bot} {
		if err := f.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: f.org.ID, ProjectID: f.pub.ID, UserID: &u.ID, Role: "maintainer"}); err != nil {
			t.Fatal(err)
		}
	}
	perms := []authz.Action{authz.ProjectRead, authz.ProjectComment}
	bot, ana := f.token(t, f.bot, f.ana, perms...), f.token(t, f.ana, f.ana, perms...)
	const issues = "/api/v1/projects/acme/abierto/issues"
	const route = issues + "/1/visit"
	if code, o, _ := f.send("POST", issues, ana, `{"title":"Uno","body":"descripción"}`); code != 201 {
		t.Fatalf("abrir: %d %v", code, o)
	}
	if code, o, _ := f.send("GET", route, ana, ""); code != 200 || o["last_seen_at"] != nil || o["new_comments"] != float64(0) {
		t.Fatalf("sin visita previa: %d %v", code, o)
	}
	if code, o, _ := f.send("POST", route, ana, ""); code != 204 {
		t.Fatalf("dar por visto: %d %v", code, o)
	}
	for _, tok := range []string{bot, ana} {
		if code, o, _ := f.send("POST", issues+"/1/comments", tok, `{"body":"algo"}`); code != 201 {
			t.Fatalf("comentar: %d %v", code, o)
		}
	}
	if code, o, _ := f.send("GET", route, ana, ""); code != 200 || o["new_comments"] != float64(1) {
		t.Fatalf("solo cuenta lo de otros: %d %v", code, o)
	}
	f.send("POST", route, ana, "")
	if _, o, _ := f.send("GET", route, ana, ""); o["new_comments"] != float64(0) {
		t.Fatalf("visto: %v", o)
	}
}

// Dar por vistas todas las discusiones deja a cero las ya visitadas, solo las de quien llama.
func TestDarPorVistasTodasLasDiscusiones(t *testing.T) {
	f := setup(t)
	f.withIssues() // la conversación, y la puerta que abre las rutas de discusiones
	f.withCommunity()
	ctx := context.Background()
	for _, u := range []store.User{f.ana, f.bot} {
		if err := f.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: f.org.ID, ProjectID: f.pub.ID, UserID: &u.ID, Role: "maintainer"}); err != nil {
			t.Fatal(err)
		}
	}
	perms := []authz.Action{authz.ProjectRead, authz.ProjectComment}
	bot, ana := f.token(t, f.bot, f.ana, perms...), f.token(t, f.ana, f.ana, perms...)
	const base = "/api/v1/projects/acme/abierto/discussions"
	if code, o, _ := f.send("POST", base, ana, `{"category":"general","title":"Versiones","body":"Una al mes."}`); code != 201 {
		t.Fatalf("abrir: %d %v", code, o)
	}
	for _, tok := range []string{ana, bot} {
		if code, o, _ := f.send("POST", base+"/1/visit", tok, ""); code != 204 {
			t.Fatalf("visitar: %d %v", code, o)
		}
	}
	if code, o, _ := f.send("POST", base+"/1/comments", bot, `{"body":"vale"}`); code != 201 {
		t.Fatalf("comentar: %d %v", code, o)
	}
	if code, o, _ := f.send("POST", base+"/visit-all", bot, ""); code != 204 {
		t.Fatalf("la marca del agente es suya: %d %v", code, o)
	}
	if _, o, _ := f.send("GET", base+"/1/visit", ana, ""); o["new_comments"] != float64(1) {
		t.Fatalf("lo de otra cuenta no se mueve: %v", o)
	}
	if code, o, _ := f.send("POST", base+"/visit-all", ana, ""); code != 204 {
		t.Fatalf("todas vistas: %d %v", code, o)
	}
	if _, o, _ := f.send("GET", base+"/1/visit", ana, ""); o["new_comments"] != float64(0) {
		t.Fatalf("vistas: %v", o)
	}
}
