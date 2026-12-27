package web_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"jighub/internal/store"
)

// Qué hace una organización: la cambian sus dueños, sale en su página y lo que no es https no entra.
func TestOrganizacionDescripcionYEnlaces(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.login(t) // ana, dueña de «equipo»
	anon := &env{h: e.h, q: e.q}

	expect(t, e.get(t, "/orgs/equipo/presentacion"), 200, "Qué hace", `name="descripcion"`)
	expect(t, e.cpost(t, "/orgs/equipo/presentacion", url.Values{"descripcion": {"Herramientas para enjambres."}, "sitio": {"https://example.org/"},
		"enlace_etiqueta": {"Guía", ""}, "enlace_url": {"https://example.org/guia", ""}}), 303)
	expect(t, anon.get(t, "/equipo"), 200, "Herramientas para enjambres.", `href="https://example.org/"`, ">Guía</a>")

	// Un enlace que no es https no guarda nada y devuelve lo escrito.
	expect(t, e.cpost(t, "/orgs/equipo/presentacion", url.Values{"descripcion": {"Otra cosa"}, "enlace_etiqueta": {"Malo"},
		"enlace_url": {"javascript:alert(1)"}}), 422, "Otra cosa", "https://")
	if o, _ := e.q.GetOrgBySlug(ctx, "equipo"); o.Description != "Herramientas para enjambres." {
		t.Errorf("un envío rechazado no guarda: %q", o.Description)
	}

	// El lugar y el correo de contacto salen en la página; un correo que no lo es no guarda nada.
	expect(t, e.cpost(t, "/orgs/equipo/presentacion", url.Values{"descripcion": {"Herramientas para enjambres."}, "lugar": {"Valdivia"}, "correo_contacto": {"equipo@example.org"},
		"sitio": {"https://example.org/"}, "enlace_etiqueta": {"Guía", ""}, "enlace_url": {"https://example.org/guia", ""}}), 303)
	expect(t, anon.get(t, "/equipo"), 200, "Valdivia", `href="mailto:equipo@example.org"`)
	expect(t, e.cpost(t, "/orgs/equipo/presentacion", url.Values{"descripcion": {"x"}, "correo_contacto": {"no"}}), 422, "dirección")

	// Un envío sin los campos de «Qué hace» no los borra.
	expect(t, e.cpost(t, "/orgs/equipo/presentacion", url.Values{"readme": {"Hola"}}), 303)
	expect(t, anon.get(t, "/equipo"), 200, "Herramientas para enjambres.", ">Guía</a>")

	// Quien no es dueña no los cambia.
	beto, _ := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "beto", DisplayName: "Beto"})
	other := &env{h: e.h, q: e.q, srv: e.srv, service: e.service, pl: e.pl}
	other.sessionFor(t, beto.ID)
	expect(t, other.cpost(t, "/orgs/equipo/presentacion", url.Values{"descripcion": {"mío"}}), 403)
	if strings.Contains(body(anon.get(t, "/equipo")), "mío") {
		t.Error("otra persona no cambia la página de la organización")
	}

	// Vaciar quita los enlaces.
	expect(t, e.cpost(t, "/orgs/equipo/presentacion", url.Values{"descripcion": {""}, "sitio": {""}}), 303)
	if strings.Contains(body(anon.get(t, "/equipo")), ">Guía</a>") {
		t.Error("vaciar el formulario quita los enlaces")
	}
}

// La marca de dominio verificado sale cuando el sitio publicado está en él, y no antes.
func TestOrganizacionDominioVerificado(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.login(t)
	anon := &env{h: e.h, q: e.q}
	org, err := e.q.GetOrgBySlug(ctx, "equipo")
	if err != nil {
		t.Fatal(err)
	}
	d, err := e.q.CreateOrgDomain(ctx, store.CreateOrgDomainParams{OrgID: org.ID, Domain: "example.org", Token: "reto"})
	if err != nil {
		t.Fatal(err)
	}
	expect(t, e.cpost(t, "/orgs/equipo/presentacion", url.Values{"descripcion": {""}, "sitio": {"https://docs.example.org/"}}), 303)
	if strings.Contains(body(anon.get(t, "/equipo")), "Dominio verificado") {
		t.Error("un dominio sin verificar no marca nada")
	}
	if _, err := e.q.VerifyOrgDomain(ctx, d.ID); err != nil {
		t.Fatal(err)
	}
	expect(t, anon.get(t, "/equipo"), 200, "Dominio verificado: example.org")
}

// Buscar en la página de una organización filtra lo que ya se ve, sin añadir nada.
func TestOrganizacionBuscaProyectos(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	anon := &env{h: e.h, q: e.q}
	expect(t, anon.get(t, "/equipo?buscar=no-hay-nada-asi"), 200, "Ningún proyecto coincide", `name="buscar"`)
}

// Sin versiones publicadas la página no lleva la sección.
func TestOrganizacionSinVersiones(t *testing.T) {
	e := newEnv(t)
	anon := &env{h: e.h, q: e.q}
	if strings.Contains(body(anon.get(t, "/equipo")), "Últimas versiones") {
		t.Error("sin versiones no hay sección")
	}
}

// El texto para miembros sale a los miembros y a nadie más.
func TestOrganizacionTextoParaMiembros(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.login(t)
	expect(t, e.cpost(t, "/orgs/equipo/presentacion", url.Values{"descripcion": {""}, "readme_miembros": {"Contraseña de la cafetera"}}), 303)
	expect(t, e.get(t, "/equipo"), 200, "Para los miembros", "Contraseña de la cafetera")
	eva, _ := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "eva", DisplayName: "Eva"})
	other := &env{h: e.h, q: e.q, srv: e.srv, service: e.service, pl: e.pl}
	other.sessionFor(t, eva.ID)
	for _, who := range []*env{other, {h: e.h, q: e.q}} {
		if strings.Contains(body(who.get(t, "/equipo")), "cafetera") {
			t.Error("quien no es miembro no lo ve")
		}
	}
}

// Un miembro que no quiere salir deja de estar en la lista, y puede volver.
func TestOrganizacionNoMostrarme(t *testing.T) {
	e := newEnv(t)
	e.login(t) // ana
	anon := &env{h: e.h, q: e.q}
	expect(t, e.get(t, "/equipo"), 200, "No mostrarme aquí")
	expect(t, anon.get(t, "/equipo"), 200, `href="/u/ana"`)
	expect(t, e.cpost(t, "/orgs/equipo/mostrarme", url.Values{"mostrar": {"no"}}), 303)
	if strings.Contains(body(anon.get(t, "/equipo")), `href="/u/ana"`) {
		t.Error("quien pidió no salir no sale")
	}
	expect(t, e.get(t, "/equipo"), 200, "Mostrarme aquí")
	expect(t, e.cpost(t, "/orgs/equipo/mostrarme", url.Values{"mostrar": {"si"}}), 303)
	expect(t, anon.get(t, "/equipo"), 200, `href="/u/ana"`)
}

// El feed de versiones de una organización se lee sin cuenta y no lo tiene una que no existe.
func TestOrganizacionFeedDeVersiones(t *testing.T) {
	e := newEnv(t)
	anon := &env{h: e.h, q: e.q}
	expect(t, anon.get(t, "/orgs/equipo/versiones.atom"), 200, "<feed", "Versiones de ")
	expect(t, anon.get(t, "/orgs/no-existe/versiones.atom"), 404)
}

// La vista de fuera no lleva nada de miembros.
func TestOrganizacionComoLaVenDeFuera(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	expect(t, e.cpost(t, "/orgs/equipo/presentacion", url.Values{"descripcion": {""}, "readme_miembros": {"Contraseña de la cafetera"}}), 303)
	expect(t, e.get(t, "/equipo"), 200, "cafetera", "Ver como lo ve alguien de fuera")
	page := body(e.get(t, "/equipo?como=publico"))
	if strings.Contains(page, "cafetera") || !strings.Contains(page, "Volver a tu vista") {
		t.Error("la vista de fuera no lleva el texto para miembros y deja volver")
	}
}

// Los feeds de la organización y de un tema contestan 304 a quien ya tiene lo último.
func TestFeedsDeComunidadContestan304(t *testing.T) {
	e := newEnv(t)
	for _, path := range []string{"/orgs/equipo/versiones.atom", "/temas.atom?tema=agentes"} {
		first := e.get(t, path)
		etag := first.Header().Get("ETag")
		if first.Code != http.StatusOK || etag == "" {
			t.Fatalf("%s: %d sin etiqueta", path, first.Code)
		}
		r := httptest.NewRequest(http.MethodGet, "http://localhost:8080"+path, nil)
		r.Header.Set("If-None-Match", etag)
		w := httptest.NewRecorder()
		e.h.ServeHTTP(w, r)
		if w.Code != http.StatusNotModified || w.Body.Len() != 0 {
			t.Errorf("%s: %d con %d bytes", path, w.Code, w.Body.Len())
		}
	}
}

// La página lista los proyectos de su organización que quien mira puede ver, y ninguno de otra.
func TestOrganizacionSoloListaSusProyectosVisibles(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.login(t) // ana, dueña de «equipo»
	publicJig(t, e)
	eq, _ := e.q.GetOrgBySlug(ctx, "equipo")
	ajena, err := e.q.CreateOrg(ctx, store.CreateOrgParams{Slug: "zzajena", Name: "Zzajena"})
	if err != nil {
		t.Fatal(err)
	}
	add := func(org store.Organization, slug, visibility string) {
		if _, err := e.q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: slug, Name: slug, JigdProject: slug, Visibility: visibility}); err != nil {
			t.Fatal(err)
		}
	}
	add(eq, "zzsecreto", "private")
	add(ajena, "zzdeotra", "public")
	anon := &env{h: e.h, q: e.q}

	page := expect(t, anon.get(t, "/equipo"), 200, `href="/equipo/jig"`)
	if strings.Contains(page, "zzsecreto") || strings.Contains(page, "zzdeotra") {
		t.Error("sin cuenta solo salen los públicos de la organización")
	}
	if strings.Contains(expect(t, e.get(t, "/equipo"), 200, "zzsecreto"), "zzdeotra") {
		t.Error("quien pertenece no ve proyectos de otra organización en esta página")
	}
}

// Un fijado deja de verse cuando el proyecto deja de ser público para quien mira.
func TestOrganizacionFijadoPrivadoNoSale(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.login(t) // ana, dueña de «equipo»
	jig := publicJig(t, e)
	eq, _ := e.q.GetOrgBySlug(ctx, "equipo")
	if _, err := e.pool(t).Exec(ctx, `INSERT INTO profile_pins (owner_org_id, project_id, position) VALUES ($1, $2, 1)`, eq.ID, jig.ID); err != nil {
		t.Fatal(err)
	}
	anon := &env{h: e.h, q: e.q}
	expect(t, anon.get(t, "/equipo"), 200, "perfil-fijados")
	if _, err := e.pool(t).Exec(ctx, `UPDATE projects SET visibility='private' WHERE id=$1`, jig.ID); err != nil {
		t.Fatal(err)
	}
	if page := expect(t, anon.get(t, "/equipo"), 200); strings.Contains(page, "perfil-fijados") || strings.Contains(page, `href="/equipo/jig"`) {
		t.Error("un fijado que dejó de ser público no sale a quien no tiene cuenta")
	}
}
