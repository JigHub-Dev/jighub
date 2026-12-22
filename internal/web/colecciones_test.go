package web_test

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"jighub/internal/store"
)

// seedExplore deja cuatro proyectos en «equipo»: jig y otro (públicos y listados), oculto (privado) y sinlistar (público sin pedir Explorar).
func seedExplore(t *testing.T, e *env) {
	t.Helper()
	ctx := context.Background()
	org, _ := e.q.GetOrgBySlug(ctx, "equipo")
	jig, _ := e.q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: "jig"})
	if _, err := e.pool(t).Exec(ctx, `UPDATE projects SET visibility='public', listed=true, description='Control de versiones', topics='{agentes,jig}' WHERE id=$1`, jig.ID); err != nil {
		t.Fatal(err)
	}
	for _, p := range []struct{ slug, vis string }{{"otro", "public"}, {"oculto", "private"}, {"sinlistar", "public"}} {
		if _, err := e.q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: p.slug, Name: p.slug, JigdProject: p.slug, Visibility: p.vis}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := e.pool(t).Exec(ctx, `UPDATE projects SET listed=true, topics='{agentes,rust}' WHERE slug='otro'`); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool(t).Exec(ctx, `UPDATE projects SET listed=true, topics='{agentes}' WHERE slug='oculto'`); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool(t).Exec(ctx, `UPDATE projects SET listed=false, topics='{agentes}' WHERE slug='sinlistar'`); err != nil {
		t.Fatal(err)
	}
}

func admin(t *testing.T, e *env, handle string) {
	t.Helper()
	if _, err := e.pool(t).Exec(context.Background(), `UPDATE users SET is_instance_admin = true WHERE handle = $1`, handle); err != nil {
		t.Fatal(err)
	}
}

func TestColecciones(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	seedExplore(t, e)
	e.login(t)
	admin(t, e, "ana")
	anon := &env{h: e.h, q: e.q}
	beto, _ := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "beto", DisplayName: "Beto"})
	other := &env{h: e.h, q: e.q, srv: e.srv, service: e.service, pl: e.pl}
	other.sessionFor(t, beto.ID)

	// Quien no administra ni es dueño de una organización no crea colecciones.
	if w := other.get(t, "/colecciones/nueva"); w.Code != http.StatusForbidden {
		t.Errorf("beto no cura colecciones: %d", w.Code)
	}
	if w := other.cpost(t, "/colecciones", url.Values{"titulo": {"mía"}, "donde": {""}}); w.Code != http.StatusForbidden {
		t.Errorf("beto no crea una colección de la instalación: %d", w.Code)
	}
	if w := anon.get(t, "/colecciones/nueva"); w.Code != http.StatusSeeOther {
		t.Errorf("sin sesión se pide entrar: %d", w.Code)
	}
	expect(t, e.get(t, "/colecciones/nueva"), 200, "Nueva colección", "La instalación (administración)", "Equipo")

	// Solo proyectos públicos y listados; nada se guarda si uno no vale.
	for _, bad := range []string{"equipo/oculto", "equipo/sinlistar", "equipo/nada", "sin-barra"} {
		w := e.cpost(t, "/colecciones", url.Values{"titulo": {"Mala"}, "donde": {""}, "proyectos": {"equipo/jig\n" + bad}})
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("%q debería rechazarse: %d", bad, w.Code)
		}
		if b := body(w); !strings.Contains(b, "Revisa 1 campo") || !strings.Contains(b, "Mala") {
			t.Errorf("el error sale junto al formulario con lo escrito: %.300s", b)
		}
	}
	if cs, _ := e.pool(t).Exec(ctx, `SELECT 1 FROM collections`); cs.RowsAffected() != 0 {
		t.Fatal("una colección rechazada no deja nada")
	}
	if w := e.cpost(t, "/colecciones", url.Values{"titulo": {"Sí"}, "donde": {""}, "direccion": {"nueva"}}); w.Code != http.StatusUnprocessableEntity {
		t.Errorf("«nueva» no es una dirección: %d", w.Code)
	}

	// Crear una colección de la instalación; la dirección sale del título.
	w := e.cpost(t, "/colecciones", url.Values{"titulo": {"Agentes para <empezar>"}, "descripcion": {"Lo mejor para entrar."}, "donde": {""}, "proyectos": {"equipo/jig\nequipo/otro"}})
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/colecciones/agentes-para-empezar" {
		t.Fatalf("crear: %d %s", w.Code, w.Header().Get("Location"))
	}
	b := expect(t, anon.get(t, "/colecciones/agentes-para-empezar"), 200, "Agentes para &lt;empezar&gt;", "Lo mejor para entrar.", "2 proyectos", "curada por la administración", "equipo/jig", "equipo/otro")
	if strings.Contains(b, "Editar colección") {
		t.Error("anónimo no ve editar")
	}
	if strings.Index(b, ">equipo/jig<") > strings.Index(b, ">equipo/otro<") {
		t.Error("los proyectos van en el orden de la lista")
	}
	expect(t, anon.get(t, "/colecciones"), 200, "Agentes para &lt;empezar&gt;", "2 proyectos")
	// Una dirección repetida no se admite.
	if w := e.cpost(t, "/colecciones", url.Values{"titulo": {"Otra"}, "donde": {""}, "direccion": {"agentes-para-empezar"}}); w.Code != http.StatusUnprocessableEntity {
		t.Errorf("dirección repetida: %d", w.Code)
	}

	// Un proyecto que deja de ser público desaparece de la colección (y se avisa a quien la cura).
	if _, err := e.pool(t).Exec(ctx, `UPDATE projects SET visibility='private' WHERE slug='otro'`); err != nil {
		t.Fatal(err)
	}
	b = expect(t, anon.get(t, "/colecciones/agentes-para-empezar"), 200, "1 proyecto", "equipo/jig")
	if strings.Contains(b, ">equipo/otro<") {
		t.Error("un proyecto que ya no es público no se muestra en una colección")
	}
	expect(t, e.get(t, "/colecciones/agentes-para-empezar"), 200, "1 proyecto de la lista no se muestra", "Editar colección")
	// Una colección sin nada que mostrar solo la ven quienes la curan.
	if _, err := e.pool(t).Exec(ctx, `UPDATE projects SET visibility='private' WHERE slug='jig'`); err != nil {
		t.Fatal(err)
	}
	if w := anon.get(t, "/colecciones/agentes-para-empezar"); w.Code != 404 {
		t.Errorf("sin proyectos que mostrar no existe para el público: %d", w.Code)
	}
	if strings.Contains(body(anon.get(t, "/colecciones")), "Agentes para") {
		t.Error("una colección vacía no se lista al público")
	}
	expect(t, e.get(t, "/colecciones/agentes-para-empezar"), 200, "no tiene proyectos que mostrar", "2 proyectos de la lista no se muestran porque ya no son públicos")
	expect(t, e.get(t, "/colecciones/nueva"), 200, "cuando tiene al menos un proyecto")
	for _, s := range []string{"jig", "otro"} {
		if _, err := e.pool(t).Exec(ctx, `UPDATE projects SET visibility='public' WHERE slug=$1`, s); err != nil {
			t.Fatal(err)
		}
	}

	// Editar: cambia título y lista; la dirección queda.
	expect(t, e.get(t, "/colecciones/agentes-para-empezar/editar"), 200, "Editar colección", "equipo/jig", "Borrar esta colección", `hx-confirm="¿Borrar la colección`)
	expect(t, e.cpost(t, "/colecciones/agentes-para-empezar/editar", url.Values{"titulo": {"Para empezar"}, "descripcion": {"Nueva."}, "proyectos": {"equipo/otro"}}), 303)
	b = expect(t, anon.get(t, "/colecciones/agentes-para-empezar"), 200, "Para empezar", "Nueva.", "1 proyecto", "equipo/otro")
	if strings.Contains(b, ">equipo/jig<") {
		t.Error("la lista editada reemplaza a la anterior")
	}
	if w := other.get(t, "/colecciones/agentes-para-empezar/editar"); w.Code != http.StatusForbidden {
		t.Errorf("beto no edita la colección de la instalación: %d", w.Code)
	}
	if w := other.cpost(t, "/colecciones/agentes-para-empezar/borrar", url.Values{}); w.Code != http.StatusForbidden {
		t.Errorf("beto no borra la colección de la instalación: %d", w.Code)
	}

	// Una organización: la curan sus dueños, no sus miembros ni otras organizaciones.
	otra, err := e.q.CreateOrg(ctx, store.CreateOrgParams{Slug: "otra", Name: "Otra"})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: otra.ID, UserID: beto.ID, Role: "owner"}); err != nil {
		t.Fatal(err)
	}
	cora, _ := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "cora", DisplayName: "Cora"})
	if err := e.q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: otra.ID, UserID: cora.ID, Role: "maintainer"}); err != nil {
		t.Fatal(err)
	}
	expect(t, other.get(t, "/colecciones/nueva"), 200, "Otra")
	if w := other.cpost(t, "/colecciones", url.Values{"titulo": {"Del equipo"}, "donde": {"equipo"}}); w.Code != http.StatusForbidden {
		t.Errorf("beto no cura colecciones de una organización ajena: %d", w.Code)
	}
	w = other.cpost(t, "/colecciones", url.Values{"titulo": {"Lo de Otra"}, "donde": {"otra"}, "proyectos": {"equipo/jig"}})
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/colecciones/lo-de-otra" {
		t.Fatalf("beto cura la de Otra: %d %s", w.Code, w.Header().Get("Location"))
	}
	expect(t, anon.get(t, "/colecciones/lo-de-otra"), 200, "curada por", `<a href="/otra">otra</a>`)
	if cw := (&env{h: e.h, q: e.q, srv: e.srv, service: e.service, pl: e.pl}); true {
		cw.sessionFor(t, cora.ID)
		if w := cw.get(t, "/colecciones/nueva"); w.Code != http.StatusForbidden {
			t.Errorf("un miembro que no es dueño no cura: %d", w.Code)
		}
		if w := cw.get(t, "/colecciones/lo-de-otra/editar"); w.Code != http.StatusForbidden {
			t.Errorf("un miembro que no es dueño no edita: %d", w.Code)
		}
	}
	expect(t, e.get(t, "/colecciones/lo-de-otra/editar"), 200, "Editar colección") // la administración cura cualquiera
	expect(t, other.cpost(t, "/colecciones/lo-de-otra/editar", url.Values{"titulo": {"Lo de Otra"}, "proyectos": {"equipo/jig\nequipo/otro"}}), 303)
	expect(t, anon.get(t, "/colecciones/lo-de-otra"), 200, "2 proyectos")

	// Una organización que pasa a privada (la suspensión la cierra sin quitarle sus colecciones) no publica las suyas.
	setOrgPrivate(t, e, "otra", true)
	dani, _ := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "dani", DisplayName: "Dani"})
	outsider := &env{h: e.h, q: e.q, srv: e.srv, service: e.service, pl: e.pl}
	outsider.sessionFor(t, dani.ID)
	for _, path := range []string{"/colecciones/lo-de-otra", "/colecciones/lo-de-otra/editar"} {
		if w := outsider.get(t, path); w.Code != http.StatusNotFound {
			t.Errorf("%s de una organización privada, desde fuera: %d", path, w.Code)
		}
	}
	if w := anon.get(t, "/colecciones/lo-de-otra"); w.Code != http.StatusNotFound {
		t.Errorf("colección de una organización privada, sin cuenta: %d", w.Code)
	}
	if strings.Contains(body(anon.get(t, "/colecciones")), "Lo de Otra") {
		t.Error("la colección de una organización privada no se lista a quien no la ve")
	}
	expect(t, other.get(t, "/colecciones/lo-de-otra"), 200, "Lo de Otra")
	setOrgPrivate(t, e, "otra", false)

	// Borrar.
	if w := e.cpost(t, "/colecciones/lo-de-otra/borrar", url.Values{}); w.Code != http.StatusSeeOther {
		t.Fatalf("borrar: %d", w.Code)
	}
	if w := anon.get(t, "/colecciones/lo-de-otra"); w.Code != 404 {
		t.Errorf("borrada: %d", w.Code)
	}
}

func TestColeccionNuevaNoOfreceOrganizacionesPrivadas(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.login(t)
	admin(t, e, "ana")
	org, err := e.q.GetOrgBySlug(ctx, "equipo")
	if err != nil {
		t.Fatal(err)
	}
	expect(t, e.get(t, "/colecciones/nueva"), 200, `value="equipo"`)
	if err := e.q.SetOrgPrivate(ctx, store.SetOrgPrivateParams{ID: org.ID, Private: true}); err != nil {
		t.Fatal(err)
	}
	b := expect(t, e.get(t, "/colecciones/nueva"), 200, "La instalación (administración)")
	nada(t, "colección nueva", b, `value="equipo"`)
}
