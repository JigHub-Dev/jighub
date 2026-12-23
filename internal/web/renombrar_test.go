package web_test

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"jighub/internal/store"
)

// acme crea una organización pública de la que es dueña la cuenta de la sesión («ana»), con un proyecto privado.
func (e *env) acme(t *testing.T) {
	t.Helper()
	ctx := context.Background()
	org, err := e.q.CreateOrg(ctx, store.CreateOrgParams{Slug: "acme", Name: "Acme"})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: org.ID, UserID: mustUser(t, e, "ana").ID, Role: "owner"}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: "web", Name: "Web", JigdProject: "acme.web", Visibility: "private"}); err != nil {
		t.Fatal(err)
	}
}

func redirects(t *testing.T, e *env, from, to string) {
	t.Helper()
	w := e.get(t, from)
	if w.Code != http.StatusTemporaryRedirect || w.Header().Get("Location") != to {
		t.Errorf("GET %s: %d %q, se esperaba 307 a %q", from, w.Code, w.Header().Get("Location"), to)
	}
}

func TestRenombrarOrganizacionRedirigeSoloAQuienVe(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	e.acme(t)
	e.sessionFor(t, mustUser(t, e, "ana").ID)

	expect(t, e.get(t, "/orgs/acme/nombre"), http.StatusOK, "Nombre nuevo")
	expect(t, e.get(t, "/orgs/equipo/nombre"), http.StatusOK, "la configuración del servidor")

	w := e.cpost(t, "/orgs/acme/nombre", url.Values{"nombre": {"acme-lab"}, "confirmar": {"acme"}})
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/orgs/acme-lab/nombre" {
		t.Fatalf("%d %q: %.300s", w.Code, w.Header().Get("Location"), body(w))
	}
	redirects(t, e, "/acme/web", "/acme-lab/web")
	redirects(t, e, "/acme/web/issues?estado=cerrados", "/acme-lab/web/issues?estado=cerrados")
	redirects(t, e, "/orgs/acme/miembros", "/orgs/acme-lab/miembros")
	redirects(t, e, "/api/v1/orgs/acme", "/api/v1/orgs/acme-lab") // la organización es pública

	mine := e.cookie
	e.cookie = nil
	// Recibe lo mismo que por un nombre que nunca existió (con la barra final, el enrutador redirige cualquiera).
	for _, path := range []string{"/acme/web", "/acme/web/", "/acme/web/issues"} {
		got, none := e.get(t, path), e.get(t, strings.Replace(path, "acme", "nadie", 1))
		to := got.Header().Get("Location")
		if got.Code != none.Code || strings.Replace(to, "acme", "nadie", 1) != none.Header().Get("Location") {
			t.Errorf("a quien no ve el proyecto privado, %s: %d %q; por un nombre que no existe: %d %q", path, got.Code, to, none.Code, none.Header().Get("Location"))
		}
	}
	redirects(t, e, "/orgs/acme/proyectos", "/orgs/acme-lab/proyectos")
	e.cookie = mine
}

func TestRenombrarCuentaYProyecto(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	e.acme(t)
	e.sessionFor(t, mustUser(t, e, "ana").ID)

	expect(t, e.get(t, "/acme/web/ajustes/nombre"), http.StatusOK, "Dirección nueva", "acme.web")
	w := e.cpost(t, "/acme/web/ajustes/nombre", url.Values{"nombre": {"sitio"}, "confirmar": {"web"}})
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/acme/sitio" {
		t.Fatalf("%d %q: %.300s", w.Code, w.Header().Get("Location"), body(w))
	}
	redirects(t, e, "/acme/web/issues", "/acme/sitio/issues")

	expect(t, e.get(t, "/ajustes/nombre"), http.StatusOK, "Nombre de usuario nuevo")
	w = e.cpost(t, "/ajustes/nombre", url.Values{"nombre": {"ana-ruiz"}, "confirmar": {"ana"}})
	if w.Code != http.StatusSeeOther {
		t.Fatalf("%d: %.300s", w.Code, body(w))
	}
	mustUser(t, e, "ana-ruiz")
	redirects(t, e, "/u/ana", "/u/ana-ruiz")
}

// CODEOWNERS escrito con el nombre de antes sigue sugiriendo a la misma cuenta, y pedirle revisión le avisa.
func TestRenombrarCodeownersSugiereConElNombreDeAntes(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	ctx := context.Background()
	org, err := e.q.GetOrgBySlug(ctx, "equipo")
	if err != nil {
		t.Fatal(err)
	}
	bea, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "bea", DisplayName: "Bea"})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: org.ID, UserID: bea.ID, Role: "owner"}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.q.RenameUserHandle(ctx, store.RenameUserHandleParams{NewHandle: "beatriz", ID: bea.ID}); err != nil {
		t.Fatal(err)
	}
	if err := e.q.AddRenamedName(ctx, store.AddRenamedNameParams{Kind: "user", Slug: "bea", Subject: bea.ID, RenamedBy: &bea.ID}); err != nil {
		t.Fatal(err)
	}
	lastJigd.mu.Lock()
	lastJigd.files = map[string]string{"CODEOWNERS": "* @bea\n"}
	lastJigd.mu.Unlock()

	mustContain(t, "cambio", body(e.get(t, "/equipo/jig/cambio/2")), "Revisores sugeridos", "beatriz")
	if w := e.post(t, "/equipo/jig/cambio/2/solicitudes", url.Values{"quien": {"bea"}}, nil); w.Code != http.StatusSeeOther {
		t.Fatalf("pedir con el nombre de antes: %d", w.Code)
	}
	notices, err := e.q.ListNoticesForUser(ctx, store.ListNoticesForUserParams{RecipientUserID: &bea.ID, Limit: 10})
	if err != nil || len(notices) != 1 || notices[0].Kind != "review_request" {
		t.Fatalf("aviso: %+v %v", notices, err)
	}
}
