package web_test

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"jighub/internal/store"
)

// Listas de una organización y orden dentro de una lista (docs/COMUNIDAD-WEB.md, «Perfil completo»).
func TestListasDeOrganizacionYOrden(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.login(t) // ana es dueña de «equipo»
	jig := publicJig(t, e)
	eq, _ := e.q.GetOrgBySlug(ctx, "equipo")
	newProject := func(slug, visibility string) store.Project {
		p, err := e.q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: eq.ID, Slug: slug, Name: slug, JigdProject: slug, Visibility: visibility})
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	otro, secreto := newProject("otro", "public"), newProject("secreto", "private")
	anon := &env{h: e.h, q: e.q}

	// Sin listas: el índice lo dice y solo quien dirige ve el formulario; no hay casilla de privada.
	if b := expect(t, anon.get(t, "/orgs/equipo/listas"), 200, "No tiene listas públicas"); strings.Contains(b, "Crear lista") {
		t.Error("sin sesión no se crean listas")
	}
	if b := expect(t, e.get(t, "/orgs/equipo/listas"), 200, "Crear lista"); strings.Contains(b, `name="privada"`) {
		t.Error("las listas de organización son siempre públicas")
	}
	w := e.cpost(t, "/orgs/equipo/listas", url.Values{"nombre": {"Para empezar"}, "privada": {"on"}})
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/orgs/equipo/listas/para-empezar" {
		t.Fatalf("crear: %d %s", w.Code, w.Header().Get("Location"))
	}
	const list = "/orgs/equipo/listas/para-empezar"
	for _, p := range []store.Project{jig, otro, secreto} {
		expect(t, e.cpost(t, list+"/proyectos", url.Values{"proyecto": {p.ID.String()}, "accion": {"anadir"}}), 303)
	}
	b := expect(t, anon.get(t, list), 200, "Para empezar", "equipo/jig", "equipo/otro")
	if strings.Contains(b, "secreto") {
		t.Error("un proyecto privado no entra en la lista")
	}
	// Lo último añadido va primero; subir lo cambia.
	order := func(body string) string {
		if strings.Index(body, ">equipo/jig<") < strings.Index(body, ">equipo/otro<") {
			return "jig,otro"
		}
		return "otro,jig"
	}
	if got := order(b); got != "otro,jig" {
		t.Errorf("orden inicial: %s", got)
	}
	expect(t, e.cpost(t, list+"/proyectos", url.Values{"proyecto": {jig.ID.String()}, "accion": {"subir"}}), 303)
	if got := order(body(anon.get(t, list))); got != "jig,otro" {
		t.Errorf("tras subir: %s", got)
	}
	expect(t, e.cpost(t, list+"/proyectos", url.Values{"proyecto": {jig.ID.String()}, "accion": {"bajar"}}), 303)
	if got := order(body(anon.get(t, list))); got != "otro,jig" {
		t.Errorf("tras bajar: %s", got)
	}

	// Se ve en la página de la organización, y solo cuenta lo que sigue siendo público.
	expect(t, anon.get(t, "/equipo"), 200, "Listas", `href="`+list+`"`, "2 proyectos")
	if _, err := e.pool(t).Exec(ctx, `UPDATE projects SET visibility = 'private' WHERE id = $1`, otro.ID); err != nil {
		t.Fatal(err)
	}
	expect(t, anon.get(t, "/equipo"), 200, "1 proyecto")
	expect(t, e.get(t, list), 200, "dejaron de ser públicos")

	// Quien no dirige la organización no la toca.
	beto, _ := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "beto", DisplayName: "Beto"})
	other := &env{h: e.h, q: e.q, srv: e.srv, service: e.service, pl: e.pl}
	other.sessionFor(t, beto.ID)
	for _, path := range []string{"/orgs/equipo/listas", list, list + "/borrar", list + "/proyectos"} {
		if w := other.cpost(t, path, url.Values{"nombre": {"Mía"}, "proyecto": {jig.ID.String()}}); w.Code != http.StatusForbidden {
			t.Errorf("POST %s de otra persona: %d", path, w.Code)
		}
	}
	expect(t, e.cpost(t, list+"/borrar", url.Values{}), 303)
	if w := anon.get(t, list); w.Code != http.StatusNotFound {
		t.Errorf("lista borrada: %d", w.Code)
	}
}
