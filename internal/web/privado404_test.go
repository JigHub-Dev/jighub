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

// Un proyecto o una organización que no se ven responden igual que los que no existen en todas sus rutas, sin sesión y con una
// sesión sin permiso: mismo código, mismas cabeceras y mismo cuerpo.
func TestLoPrivadoRespondeComoLoInexistente(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.login(t)
	org, err := e.q.CreateOrg(ctx, store.CreateOrgParams{Slug: "qx-oculta", Name: "Oculta", Private: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: "qx-secreto", Name: "Secreto", JigdProject: "qx-secreto", Visibility: "private"}); err != nil {
		t.Fatal(err)
	}
	outsider, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "beto", DisplayName: "Beto"})
	if err != nil {
		t.Fatal(err)
	}
	names := strings.NewReplacer("qx-oculta", "qx-nada", "qx-secreto", "qx-ficticio")
	const p = "/qx-oculta/qx-secreto"
	gets := []string{
		p, p + "/", p + "/archivo/README.md", p + "/crudo/@1/README.md", p + "/cambio/1", p + "/cambio/1/archivos", p + "/tronco", p + "/eventos",
		p + "/issues", p + "/issues/1", p + "/propuestas", p + "/discusiones", p + "/discusiones/1", p + "/comunidad", p + "/ajustes",
		p + "/para-empezar.atom", p + "/tronco.atom?verificado=1", p + "/versiones", p + "/versiones.atom", p + "/versiones/ultima", p + "/versiones/v1/descargar/a.tar.gz", p + "/descargar/a.zip",
		p + "/versiones/ultima/descargar/codigo.tar.gz",
		p + "/insignia/verde.svg", p + "/insignia/version.svg", p + "/insignia/tareas.svg", p + "/insignia/cobertura.svg", p + "/insignia/propuestas.svg", p + "/gasto", p + "/gasto.svg", p + "/tarjeta.png", p + "/traer", p + "/no-hay-tal-pagina",
		"/qx-oculta", "/qx-oculta/tarjeta.png", "/qx-oculta/tableros", "/qx-oculta/tableros/1",
		"/orgs/qx-oculta", "/orgs/qx-oculta/proyectos", "/orgs/qx-oculta/miembros", "/orgs/qx-oculta/equipos", "/orgs/qx-oculta/agentes",
		"/orgs/qx-oculta/listas", "/orgs/qx-oculta/presentacion", "/orgs/qx-oculta/diseno", "/orgs/qx-oculta/auditoria", "/orgs/qx-oculta/facturacion",
		"/orgs/qx-oculta/discusiones",
	}
	posts := []string{
		p + "/estrella", p + "/observar", p + "/issues", p + "/discusiones", p + "/derivar", p + "/traer", p + "/ajustes/visibilidad",
		p + "/cambio/1/comentarios", p + "/gasto/imagen", p + "/gasto/presupuesto",
		"/qx-oculta/tableros", "/orgs/qx-oculta/seguir", "/orgs/qx-oculta/patrocinar", "/orgs/qx-oculta/presentacion", "/orgs/qx-oculta/proyectos",
		"/orgs/qx-oculta/diseno",
	}
	form := url.Values{"accion": {"seguir"}, "titulo": {"x"}, "body": {"x"}, "nivel": {"todo"}}
	compare := func(who *env, label, method, path string) {
		t.Helper()
		send := func(to string) *httptest.ResponseRecorder {
			if method == http.MethodPost {
				return who.cpost(t, to, form)
			}
			return who.get(t, to)
		}
		h, m := send(path), send(names.Replace(path))
		want := http.StatusNotFound
		if path == p { // sin la barra final el enrutador añade la barra antes de mirar nada: la redirección tampoco puede delatar
			want = http.StatusTemporaryRedirect
		}
		if h.Code != want || m.Code != want {
			t.Errorf("%s %s %s: %d; lo inexistente: %d", label, method, path, h.Code, m.Code)
			return
		}
		for _, k := range []string{"Content-Type", "Cache-Control", "Location", "Set-Cookie"} {
			if a, b := names.Replace(h.Header().Get(k)), m.Header().Get(k); a != b {
				t.Errorf("%s %s %s, cabecera %s: %q; lo inexistente: %q", label, method, path, k, a, b)
			}
		}
		if names.Replace(pageNonce.ReplaceAllString(body(h), "")) != pageNonce.ReplaceAllString(body(m), "") {
			t.Errorf("%s %s %s: el cuerpo se distingue del de lo inexistente", label, method, path)
		}
	}
	anon := &env{h: e.h, q: e.q}
	stranger := &env{h: e.h, q: e.q, pl: e.pl}
	stranger.sessionFor(t, outsider.ID)
	for _, path := range gets {
		compare(anon, "sin sesión", http.MethodGet, path)
		compare(stranger, "sin permiso", http.MethodGet, path)
	}
	for _, path := range posts {
		compare(anon, "sin sesión", http.MethodPost, path)
		compare(stranger, "sin permiso", http.MethodPost, path)
	}
	// La página dice lo mismo en los dos casos y ofrece entrar y volver a la misma dirección.
	expect(t, anon.get(t, p+"/issues"), http.StatusNotFound, "Entra para verlo", `href="/entrar?volver=%2Fqx-oculta%2Fqx-secreto%2Fissues"`)
	expect(t, anon.get(t, "/qx-nada"), http.StatusNotFound, "Entra para verlo", `href="/entrar?volver=%2Fqx-nada"`)
}

// «Entrar» vuelve a la dirección pedida, y solo si es de esta web: nada de redirección abierta.
func TestVolverSoloARutasPropias(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	anon := &env{h: e.h, q: e.q}
	remembered := func(to string) *http.Cookie {
		t.Helper()
		for _, c := range anon.get(t, "/entrar?volver="+url.QueryEscape(to)).Result().Cookies() {
			if c.Name == "jighub_volver" && c.MaxAge > 0 {
				return c
			}
		}
		return nil
	}
	for _, bad := range []string{"https://otro.example/x", "//otro.example", "/\\otro.example", "/\t/otro.example", "javascript:alert(1)", "otro.example", ""} {
		if c := remembered(bad); c != nil {
			t.Errorf("%q no se recuerda", bad)
		}
		if w := e.get(t, "/entrar?volver="+url.QueryEscape(bad)); w.Header().Get("Location") != "/proyectos" {
			t.Errorf("con sesión, %q lleva a %q", bad, w.Header().Get("Location"))
		}
	}
	const to = "/equipo/jig/issues?estado=cerrados"
	c := remembered(to)
	if c == nil {
		t.Fatal("una ruta propia se recuerda")
	}
	r := httptest.NewRequest(http.MethodGet, origin+"/proyectos", nil)
	r.AddCookie(e.cookie)
	r.AddCookie(c)
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, r)
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != to {
		t.Errorf("al entrar se vuelve: %d %q", w.Code, w.Header().Get("Location"))
	}
	if got := e.get(t, "/entrar?volver="+url.QueryEscape(to)).Header().Get("Location"); got != to {
		t.Errorf("con sesión se va directo: %q", got)
	}
}
