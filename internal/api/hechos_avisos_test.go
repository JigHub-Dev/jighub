package api_test

import (
	"context"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/hechos"
	"jighub/internal/store"
)

// Publicar y retirar un proyecto avisa a quien lo administra, también cuando lo hace un agente suyo.
func TestCambiarLaVisibilidadAvisaAQuienAdministra(t *testing.T) {
	m := withAccounts(t)
	m.projectRole(t, m.priv, m.ana, "owner")
	m.projectRole(t, m.priv, m.bot, "contributor")
	bot := m.token(t, m.bot, m.ana, authz.ProjectRead, authz.ProjectVisibility)
	if code, obj, _ := m.send("PUT", "/api/v1/projects/acme/cerrado/visibility", bot, `{"visibility":"public"}`); code != 200 {
		t.Fatalf("publicar: %d %v", code, obj)
	}
	rows, err := m.q.ListInbox(context.Background(), store.ListInboxParams{UserID: m.ana.ID, MaxFilas: 50})
	if err != nil {
		t.Fatal(err)
	}
	var titles, bodies []string
	for _, n := range rows {
		if n.Kind == "visibilidad" {
			titles, bodies = append(titles, n.Title), append(bodies, n.Body)
		}
	}
	if len(titles) != 1 || titles[0] != "acme/cerrado pasó de privado a público" {
		t.Fatalf("avisos: %v", titles)
	}
	if want := "Lo hizo @" + m.bot.Handle + " (responde @" + m.ana.Handle + ")."; bodies[0] != want {
		t.Fatalf("quién: %q, se esperaba %q", bodies[0], want)
	}
	// Quien no administra no recibe nada.
	other, err := m.q.ListInbox(context.Background(), store.ListInboxParams{UserID: m.beto.ID, MaxFilas: 50})
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range other {
		if n.Kind == "visibilidad" {
			t.Fatalf("aviso a quien no administra: %q", n.Title)
		}
	}
}

// Crear un proyecto ya público es publicarlo: se apunta y se avisa como nacido público.
func TestElTituloDeUnProyectoQueNaceComoPublico(t *testing.T) {
	got := hechos.Title(hechos.Visibility, map[string]any{"from": "", "to": "public"})
	if got != "El proyecto nació público" {
		t.Fatalf("título: %q", got)
	}
}
