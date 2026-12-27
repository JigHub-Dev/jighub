package web_test

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"jighub/internal/store"
)

// Salir y quitar: cada pantalla dice qué hacer y qué se pierde, y lo que no se puede sigue sin poderse.
func TestSalirYQuitarMiembros(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	ctx := context.Background()
	org := mustOrg(t, e)
	ana := mustUser(t, e, "ana")
	quitar := func(u store.User) string { return "/orgs/equipo/miembros/" + u.ID.String() + "/quitar" }
	rol := func(u store.User) string {
		r, _ := e.q.GetOrgMemberRole(ctx, store.GetOrgMemberRoleParams{OrgID: org.ID, UserID: u.ID})
		return r
	}

	// Sola: no hay botón que vaya a fallar, se dice qué hacer, y la organización de la instalación no se ofrece borrar.
	b := expect(t, e.get(t, "/orgs/equipo/miembros"), 200, "Eres el único dueño y no hay nadie más")
	if strings.Contains(b, quitar(ana)) || strings.Contains(b, `href="/orgs/equipo/borrar">O borra`) {
		t.Error("la única persona de la organización de la instalación no puede salir ni borrarla")
	}
	// Enviarlo a mano tampoco la saca.
	e.cpost(t, quitar(ana), url.Values{})
	if rol(ana) != "owner" {
		t.Fatal("el último dueño no se va")
	}

	beto, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "beto", DisplayName: "Beto"})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: org.ID, UserID: beto.ID, Role: "contributor"}); err != nil {
		t.Fatal(err)
	}
	e.lectorDeJig(t, beto.ID)
	b = expect(t, e.get(t, "/orgs/equipo/miembros"), 200, "antes cambia el rol de otra persona", quitar(beto),
		"sus agentes salen con esa persona", "Durante 90 días", "sus agentes salen con ellos")
	if strings.Contains(b, quitar(ana)) {
		t.Error("el único dueño no tiene botón para salir")
	}
	expect(t, e.get(t, "/equipo/jig/ajustes/acceso"), 200, "¿Quitar el acceso de @beto?", "y sus agentes también lo pierden")
	b = expect(t, e.get(t, "/orgs"), 200, "Equipo")
	if strings.Contains(b, "/quitar") {
		t.Error("a quien es dueño no se le ofrece salir desde la lista")
	}

	// Quien no es dueño sale desde su lista de organizaciones, y no puede quitar a otros.
	duena := e.cookie
	e.cookie = e.loginAs(t, "beto")
	expect(t, e.get(t, "/orgs"), 200, quitar(beto), "¿Salir de equipo?", "tus agentes salen contigo")
	e.cpost(t, quitar(ana), url.Values{})
	if rol(ana) != "owner" {
		t.Fatal("quien no es dueño no quita a nadie")
	}
	w := e.cpost(t, quitar(beto), url.Values{})
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/orgs" || rol(beto) != "" {
		t.Fatalf("salir desde la lista: %d %q, rol %q", w.Code, w.Header().Get("Location"), rol(beto))
	}
	e.cookie = duena

	// Con la cuenta sin poder cerrarse, dice desde dónde salir.
	expect(t, e.get(t, "/ajustes/borrar"), 200, `href="/orgs">tus organizaciones`, `href="/proyectos">los proyectos donde participas`)
}

// Sin nadie más, una organización que no es la de la instalación se puede borrar, y la nota lo enlaza.
func TestSalirSoloOfreceBorrarLaOrganizacion(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	ctx := context.Background()
	org, err := e.q.CreateOrg(ctx, store.CreateOrgParams{Slug: "otra", Name: "Otra"})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: org.ID, UserID: mustUser(t, e, "ana").ID, Role: "owner"}); err != nil {
		t.Fatal(err)
	}
	expect(t, e.get(t, "/orgs/otra/miembros"), 200, "Eres el único dueño y no hay nadie más", `href="/orgs/otra/borrar">O borra la organización`)
}
