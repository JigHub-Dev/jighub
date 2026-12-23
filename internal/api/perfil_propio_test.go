package api_test

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"jighub/internal/authz"
)

func TestAPIPerfilPropioYSusListas(t *testing.T) {
	m := withAccounts(t)
	m.withCommunity()
	ctx := context.Background()
	perms := []authz.Action{authz.ProjectRead, authz.UserRead, authz.UserProfile}
	ana, beto := jhSession(m.ana, perms...), jhSession(m.beto, perms...)
	const profile, lists = "/api/v1/user/profile", "/api/v1/user/lists"

	// Sin el permiso no; y ningún token de agente lo lleva.
	if code, body := sendAs(m.h, jhSession(m.ana, authz.ProjectRead, authz.UserRead, authz.UserCommunity), "PATCH", profile, `{"bio":"x"}`); code != http.StatusForbidden {
		t.Fatalf("sin el permiso: %d %s", code, body)
	}
	bot := m.token(t, m.bot, m.ana, authz.ProjectRead, authz.UserRead, authz.UserCommunity)
	if code, obj, _ := m.send("PATCH", profile, bot, `{"bio":"x"}`); code != http.StatusForbidden {
		t.Fatalf("un agente sin permiso: %d %v", code, obj)
	}
	if code, obj, _ := m.send("POST", lists, bot, `{"name":"Mía"}`); code != http.StatusForbidden {
		t.Fatalf("una lista sin permiso: %d %v", code, obj)
	}

	// Lo que no es público ni se acepta ni se ignora en silencio.
	if code, body := sendAs(m.h, ana, "PATCH", profile, `{"email":"otra@example.com"}`); code != http.StatusBadRequest {
		t.Fatalf("correo: %d %s", code, body)
	}
	if code, body := sendAs(m.h, ana, "PATCH", profile, `{"bio":"Hago cosas","links":[{"label":"Blog","url":"https://example.com"}]}`); code != http.StatusOK ||
		!strings.Contains(body, "Hago cosas") {
		t.Fatalf("editar: %d %s", code, body)
	}
	// Un enlace malo no guarda nada a medias.
	if code, body := sendAs(m.h, ana, "PATCH", profile, `{"bio":"Otra","links":[{"label":"x","url":"javascript:1"}]}`); code != http.StatusUnprocessableEntity {
		t.Fatalf("enlace malo: %d %s", code, body)
	}
	if code, body := sendAs(m.h, ana, "GET", profile, ""); code != http.StatusOK || !strings.Contains(body, "Hago cosas") {
		t.Fatalf("no cambia a medias: %d %s", code, body)
	}

	if _, err := m.pool.Exec(ctx, `INSERT INTO stars (user_id, project_id) VALUES ($1, $2)`, m.ana.ID, m.pub.ID); err != nil {
		t.Fatal(err)
	}
	if code, body := sendAs(m.h, ana, "POST", lists, `{"name":"Favoritos","private":true,"add_projects":["acme/abierto"]}`); code != http.StatusCreated ||
		!strings.Contains(body, "acme/abierto") {
		t.Fatalf("crear lista: %d %s", code, body)
	}
	// La lista de otra persona no existe para quien no es su dueña.
	for _, x := range [][2]string{{"GET", ""}, {"PATCH", `{"name":"Mía"}`}, {"DELETE", ""}} {
		if code, body := sendAs(m.h, beto, x[0], lists+"/favoritos", x[1]); code != http.StatusNotFound {
			t.Fatalf("%s de otro dueño: %d %s", x[0], code, body)
		}
	}
	// Ordenar: un puesto cada vez; el de otro dueño y el token sin permiso no.
	if _, err := m.pool.Exec(ctx, `INSERT INTO stars (user_id, project_id) VALUES ($1, $2)`, m.ana.ID, m.priv.ID); err != nil {
		t.Fatal(err)
	}
	code, body := sendAs(m.h, ana, "PATCH", lists+"/favoritos", `{"add_projects":["acme/cerrado"]}`)
	first := func(s, a, b string) bool {
		return strings.Index(s, a) >= 0 && strings.Index(s, a) < strings.Index(s, b)
	}
	if code != http.StatusOK || !first(body, "acme/cerrado", "acme/abierto") {
		t.Fatalf("lo nuevo entra al principio: %d %s", code, body)
	}
	if code, body = sendAs(m.h, ana, "PATCH", lists+"/favoritos", `{"move_up":"acme/abierto"}`); code != http.StatusOK || !first(body, "acme/abierto", "acme/cerrado") {
		t.Fatalf("subir: %d %s", code, body)
	}
	if code, body = sendAs(m.h, ana, "PATCH", lists+"/favoritos", `{"move_up":"acme/abierto","move_down":"acme/cerrado"}`); code != http.StatusUnprocessableEntity {
		t.Fatalf("los dos a la vez: %d %s", code, body)
	}
	if code, obj, _ := m.send("PATCH", lists+"/favoritos", bot, `{"move_down":"acme/abierto"}`); code != http.StatusForbidden {
		t.Fatalf("un agente sin permiso no ordena: %d %v", code, obj)
	}
	if code, body = sendAs(m.h, beto, "PATCH", lists+"/favoritos", `{"move_down":"acme/abierto"}`); code == http.StatusOK {
		t.Fatalf("ordenar la de otro: %d %s", code, body)
	}
	if code, body := sendAs(m.h, ana, "DELETE", lists+"/favoritos", ""); code != http.StatusNoContent {
		t.Fatalf("borrar: %d %s", code, body)
	}
}
