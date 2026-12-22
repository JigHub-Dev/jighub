package web_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/store"
)

// openPage pide una página como la pide un navegador al entrar en ella: con eso se ofrece el diseño propio.
func (e *env) openPage(path string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodGet, origin+path, nil)
	r.Header.Set("Sec-Fetch-Dest", "document")
	if e.cookie != nil {
		r.AddCookie(e.cookie)
	}
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, r)
	return w
}

// account crea una cuenta, con rol en la organización si se da uno, y devuelve un navegador con su sesión.
func (e *env) account(t *testing.T, handle, orgSlug, role string) (*env, store.User) {
	t.Helper()
	ctx := context.Background()
	u, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: handle, DisplayName: handle})
	if err != nil {
		t.Fatal(err)
	}
	if role != "" {
		org, err := e.q.GetOrgBySlug(ctx, orgSlug)
		if err != nil {
			t.Fatal(err)
		}
		if err := e.q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: org.ID, UserID: u.ID, Role: role}); err != nil {
			t.Fatal(err)
		}
	}
	other := &env{h: e.h, q: e.q, srv: e.srv, service: e.service, pl: e.pl}
	other.sessionFor(t, u.ID)
	return other, u
}

func publishOrg(t *testing.T, e *env, slug, html string) {
	t.Helper()
	form := url.Values{"accion": {"publicar"}, "modo": {"codigo"}, "html": {html}, "css": {""}}
	if w := e.post(t, "/orgs/"+slug+"/diseno", form, nil); w.Code != http.StatusSeeOther {
		t.Fatalf("publicar: %d %s", w.Code, body(w))
	}
}

// Solo los dueños diseñan la página de su organización.
func TestDisenoDeOrganizacionSoloDuenos(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	member, _ := e.account(t, "beto", "equipo", "contributor")
	outsider, _ := e.account(t, "carla", "", "")
	anon := &env{h: e.h, q: e.q}

	expect(t, e.get(t, "/orgs/equipo/diseno"), http.StatusOK, "Diseño de la página de equipo", `action="/orgs/equipo/diseno"`)
	expect(t, e.openPage("/equipo"), http.StatusOK, `href="/orgs/equipo/diseno"`)
	for _, who := range []*env{member, outsider} {
		expect(t, who.get(t, "/orgs/equipo/diseno"), http.StatusForbidden, "Eso lo editan los dueños de la organización")
		form := url.Values{"accion": {"publicar"}, "modo": {"codigo"}, "html": {"<p>x</p>"}, "css": {""}}
		if w := who.cpost(t, "/orgs/equipo/diseno", form); w.Code != http.StatusForbidden {
			t.Errorf("publicar sin ser dueño: %d", w.Code)
		}
		if strings.Contains(body(who.openPage("/equipo")), `href="/orgs/equipo/diseno"`) {
			t.Error("se ofrece diseñar a quien no es dueño")
		}
		if w := who.frame("/orgs/equipo/diseno-doc?borrador=1"); w.Code != http.StatusNotFound {
			t.Errorf("el borrador es de los dueños: %d", w.Code)
		}
	}
	if w := anon.get(t, "/orgs/equipo/diseno"); w.Code == http.StatusOK {
		t.Errorf("sin cuenta se ve el editor: %d", w.Code)
	}
}

// El mismo limpiador y el mismo aislamiento que el perfil, con los bloques de una organización.
func TestDisenoDeOrganizacionAisladoYLimpio(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	anon := &env{h: e.h, q: e.q}
	if strings.Contains(body(anon.openPage("/equipo")), "diseno-doc") {
		t.Fatal("sin publicar no hay marco")
	}
	publishOrg(t, e, "equipo", `<script>a()</script><p onclick="a()">hola</p><jh-datos></jh-datos><jh-calendario></jh-calendario>`)

	w := anon.frame("/orgs/equipo/diseno-doc")
	csp := w.Header().Get("Content-Security-Policy")
	for _, want := range []string{"sandbox allow-top-navigation-by-user-activation; default-src 'none'; style-src 'unsafe-inline'; img-src ",
		"/orgs/equipo/; font-src ", "base-uri 'none'; form-action 'none'; frame-ancestors 'self'"} {
		if !strings.Contains(csp, want) {
			t.Errorf("a la CSP le falta %q: %s", want, csp)
		}
	}
	for _, bad := range []string{"allow-scripts", "allow-same-origin", "allow-forms", "script-src", "connect-src"} {
		if strings.Contains(csp, bad) {
			t.Errorf("la CSP no puede llevar %q: %s", bad, csp)
		}
	}
	if w.Header().Get("X-Frame-Options") != "SAMEORIGIN" || w.Header().Get("Referrer-Policy") != "no-referrer" || w.Header().Get("Cache-Control") != "private, no-store" {
		t.Errorf("cabeceras del marco: %v", w.Header())
	}
	doc := body(w)
	for _, want := range []string{"hola", `<section class="jh-datos">`} {
		if !strings.Contains(doc, want) {
			t.Errorf("falta %q en el documento", want)
		}
	}
	for _, bad := range []string{"<script", "onclick", "<jh-calendario", `class="jh-actividad-anual"`} {
		if strings.Contains(doc, bad) {
			t.Errorf("quedó %q en el documento", bad)
		}
	}
	// Abierto como página no se entrega.
	if w := anon.get(t, "/orgs/equipo/diseno-doc"); w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/equipo" {
		t.Errorf("fuera del marco: %d %q", w.Code, w.Header().Get("Location"))
	}
	expect(t, anon.openPage("/equipo"), http.StatusOK, `src="/orgs/equipo/diseno-doc"`, `sandbox="allow-top-navigation-by-user-activation"`, "Ver página normal")
	if strings.Contains(body(anon.openPage("/equipo?normal=1")), "diseno-doc") {
		t.Error("?normal=1 enseña la página normal")
	}
	if w := e.post(t, "/orgs/equipo/diseno", url.Values{"accion": {"normal"}}, nil); w.Code != http.StatusSeeOther {
		t.Fatalf("volver al normal: %d", w.Code)
	}
	if w := anon.frame("/orgs/equipo/diseno-doc"); w.Code != http.StatusNotFound {
		t.Errorf("despublicado: %d", w.Code)
	}
}

// El de una organización privada lo ve quien ve la organización; para los demás no existe, imágenes incluidas.
func TestDisenoDeOrganizacionPrivada(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	ctx := context.Background()
	ana, err := e.q.GetUserByHandle(ctx, "ana")
	if err != nil {
		t.Fatal(err)
	}
	org, err := e.q.CreateOrg(ctx, store.CreateOrgParams{Slug: "qx-cerrada", Name: "Cerrada", Private: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: org.ID, UserID: ana.ID, Role: "owner"}); err != nil {
		t.Fatal(err)
	}
	const src, hash = "https://ejemplo.invalid/logo.png", "0123456789abcdef0123456789abcdef"
	// Ya guardada: así guardar el diseño no sale a la red.
	if err := e.q.PutOrgDesignImage(ctx, store.PutOrgDesignImageParams{OrgID: org.ID, Hash: hash, Src: src, ContentType: "image/png", Data: []byte("\x89PNG\r\n\x1a\n")}); err != nil {
		t.Fatal(err)
	}
	member, beto := e.account(t, "beto", "qx-cerrada", "contributor")
	outsider, _ := e.account(t, "carla", "", "")
	anon := &env{h: e.h, q: e.q}
	publishOrg(t, e, "qx-cerrada", `<img src="`+src+`" alt="x">`)

	path := "/orgs/qx-cerrada/diseno-img/" + hash
	for _, who := range []*env{anon, outsider} {
		for _, p := range []string{"/orgs/qx-cerrada/diseno-doc", "/orgs/qx-cerrada/diseno-doc?borrador=1"} {
			if w := who.frame(p); w.Code != http.StatusNotFound {
				t.Errorf("%s: %d", p, w.Code)
			}
		}
		if w := who.get(t, path); w.Code != http.StatusNotFound {
			t.Errorf("la imagen: %d", w.Code)
		}
	}
	signedRe := regexp.MustCompile(regexp.QuoteMeta(path) + `\?k=[0-9]+\.[0-9a-f-]+\.[A-Za-z0-9_-]+`)
	signed := signedRe.FindString(body(member.frame("/orgs/qx-cerrada/diseno-doc")))
	if signed == "" {
		t.Fatal("el documento de un miembro no lleva la dirección firmada")
	}
	if w := anon.get(t, signed); w.Code != http.StatusOK || w.Header().Get("Cache-Control") != "private, no-store" { // el marco no manda cookies
		t.Errorf("con la firma: %d %q", w.Code, w.Header().Get("Cache-Control"))
	}
	if w := anon.get(t, signed+"x"); w.Code != http.StatusNotFound {
		t.Errorf("firma cambiada: %d", w.Code)
	}
	if w := member.frame("/orgs/qx-cerrada/diseno-doc?borrador=1"); w.Code != http.StatusNotFound {
		t.Errorf("el borrador es de los dueños: %d", w.Code)
	}
	// Quien deja la organización ya no la ve, tampoco con la firma que tenía.
	if _, err := e.pl.Exec(ctx, `DELETE FROM org_members WHERE org_id = $1 AND user_id = $2`, org.ID, beto.ID); err != nil {
		t.Fatal(err)
	}
	if w := anon.get(t, signed); w.Code != http.StatusNotFound {
		t.Errorf("fuera de la organización: %d", w.Code)
	}
}

// La administración de la instalación retira el diseño; los dueños no pueden publicarlo hasta que se deshaga.
func TestDisenoDeOrganizacionModeracion(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	ctx := context.Background()
	admin, zoe := e.account(t, "zoe", "", "")
	if err := e.q.SetInstanceAdmin(ctx, store.SetInstanceAdminParams{ID: zoe.ID, IsInstanceAdmin: true}); err != nil {
		t.Fatal(err)
	}
	anon := &env{h: e.h, q: e.q}
	publishOrg(t, e, "equipo", "<p>cartel</p>")

	if w := admin.cpost(t, "/moderacion/vaciar-diseno", url.Values{"organizacion": {"equipo"}, "motivo": {"abuso"}}); w.Code != http.StatusSeeOther {
		t.Fatalf("retirar: %d %s", w.Code, body(w))
	}
	gone := func(when string) {
		t.Helper()
		if w := anon.frame("/orgs/equipo/diseno-doc"); w.Code != http.StatusNotFound {
			t.Errorf("%s: %d", when, w.Code)
		}
	}
	gone("retirado")
	expect(t, e.get(t, "/orgs/equipo/diseno"), http.StatusOK, "La instalación retiró este diseño por moderación")
	w := e.cpost(t, "/orgs/equipo/diseno", url.Values{"accion": {"publicar"}, "modo": {"codigo"}, "html": {"<p>otra vez</p>"}, "css": {""}})
	if f := flashText(t, w); !strings.Contains(f, "no se ve") || strings.Contains(f, "Publicado") {
		t.Errorf("publicar retirado: %q", f)
	}
	gone("al volver a publicar")

	var id uuid.UUID
	if err := e.pl.QueryRow(ctx, `SELECT id FROM moderation_actions WHERE organization_id IS NOT NULL AND undone_at IS NULL`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	if w := admin.cpost(t, "/moderacion/acciones/"+id.String()+"/deshacer", url.Values{}); w.Code != http.StatusSeeOther {
		t.Fatalf("deshacer: %d %s", w.Code, body(w))
	}
	expect(t, anon.frame("/orgs/equipo/diseno-doc"), http.StatusOK, "cartel")
}
