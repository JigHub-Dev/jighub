package web_test

import (
	"context"
	"testing"

	"jighub/internal/store"
)

// El último día se entiende sin saber nada: Tus datos dice el orden, la guía existe sin sesión, la pantalla de borrar (hoy
// apagada) apunta a ella y salir de una organización dice qué se pierde.
func TestIrseDiceLoSiguiente(t *testing.T) {
	e := newEnv(t)
	expect(t, e.get(t, "/ayuda/llevarse-todo"), 200, "Llevarse todo e irse", "jh org exportar-proyectos", "git export", "Qué pasa al borrar la cuenta")
	e.login(t)
	expect(t, e.get(t, "/ajustes/datos"), 200, "Si te vas, llévate todo antes", `href="/ayuda/llevarse-todo"`)
	expect(t, e.get(t, "/ajustes/borrar"), 200, `href="/ayuda/llevarse-todo"`)
	x := exportEnv(t)
	expect(t, x.get(t, expBase), 200, `href="/ayuda/llevarse-todo"`)
	// Con un solo dueño no hay botón de salir: con otro, sí.
	otro, err := e.q.CreateUser(context.Background(), store.CreateUserParams{Handle: "dani", DisplayName: "Dani"})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.q.AddOrgMember(context.Background(), store.AddOrgMemberParams{OrgID: mustOrg(t, e).ID, UserID: otro.ID, Role: "owner"}); err != nil {
		t.Fatal(err)
	}
	expect(t, e.get(t, "/orgs/equipo/miembros"), 200, "Para volver hace falta otra invitación")
}
