package web_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"jighub/internal/config"
	"jighub/internal/sites"
	"jighub/internal/store"
)

const (
	siteTestHost = "jig--equipo.paginas.localhost"
	sitePreview  = "ver3--jig--equipo.paginas.localhost"
)

func withSitesDomain(c *config.Config) { c.SitesDomain = "paginas.localhost" }

// visit pide algo al host de un sitio como lo haría un navegador.
func (e *env) visit(method, host, target string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, "http://"+host+target, nil)
	r.Header.Set("Accept", "text/html,*/*")
	for _, c := range cookies {
		r.AddCookie(c)
	}
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, r)
	return w
}

func (e *env) exec(t *testing.T, sql string, args ...any) {
	t.Helper()
	if _, err := e.pl.Exec(context.Background(), sql, args...); err != nil {
		t.Fatal(err)
	}
}

// newSiteEnv enciende el sitio de equipo/jig con la visibilidad pedida.
func newSiteEnv(t *testing.T, visibility string, opts ...func(*config.Config)) *env {
	t.Helper()
	e := newEnv(t, append([]func(*config.Config){withSitesDomain}, opts...)...)
	lastJigd.files = map[string]string{"index.html": "<h1>PORTADA</h1>", "404.html": "<h1>MI-404</h1>", ".env": "SECRETO=1", "estilo.css": "body{}"}
	e.login(t)
	e.exec(t, `UPDATE projects SET visibility = $1 WHERE slug = 'jig'`, visibility)
	expect(t, e.cpost(t, "/equipo/jig/ajustes/sitio", url.Values{"carpeta": {""}, "publicar": {"verde"}}), 303)
	return e
}

var rePass = regexp.MustCompile(`pase=([A-Za-z0-9._-]+)`)

const (
	siteNonceName = "__Host-jighub-sitio-paso"
	siteName      = "__Host-jighub-sitio"
)

func siteSetCookie(w *httptest.ResponseRecorder, name string) *http.Cookie {
	for _, c := range w.Result().Cookies() {
		if c.Name == name {
			return c
		}
	}
	return nil
}

// siteStart llega sin cookie al host de un sitio que no es público: se lleva el secreto del navegador y la dirección de
// jighub (sin el host) a la que lo mandan.
func (e *env) siteStart(t *testing.T, host string) (*http.Cookie, string) {
	t.Helper()
	w := e.visit("GET", host, "/")
	to, found := strings.CutPrefix(w.Header().Get("Location"), "http://localhost:8080")
	if w.Code != http.StatusFound || !found || !strings.HasPrefix(to, "/ajustes/abrir-sitio?") {
		t.Fatalf("sin pase: %d %s", w.Code, w.Header().Get("Location"))
	}
	nonce := siteSetCookie(w, siteNonceName)
	if nonce == nil || !nonce.HttpOnly || !nonce.Secure || nonce.Path != "/" || nonce.Domain != "" || nonce.MaxAge <= 0 {
		t.Fatalf("cookie del navegador: %+v", nonce)
	}
	if strings.Contains(to, nonce.Value) {
		t.Fatal("el secreto del navegador no viaja en la dirección")
	}
	return nonce, to
}

// sitePass pide a jighub el pase del sitio con la sesión de e; devuelve también el secreto del navegador que lo pidió.
func (e *env) sitePass(t *testing.T) (string, *http.Cookie) {
	t.Helper()
	nonce, to := e.siteStart(t, siteTestHost)
	b := expect(t, e.get(t, to), 200, `http-equiv="refresh"`, "http://"+siteTestHost+"/.jighub/entrar")
	m := rePass.FindStringSubmatch(b)
	if m == nil {
		t.Fatalf("sin pase: %.400s", b)
	}
	return m[1], nonce
}

// siteSession cambia el pase por la cookie del host del sitio.
func (e *env) siteSession(t *testing.T) *http.Cookie {
	t.Helper()
	pass, nonce := e.sitePass(t)
	w := e.visit("GET", siteTestHost, "/.jighub/entrar?a=%2F&pase="+pass, nonce)
	expect(t, w, 303)
	c := siteSetCookie(w, siteName)
	if c == nil || !c.HttpOnly || !c.Secure || c.Path != "/" || c.Domain != "" {
		t.Fatalf("cookie del sitio: %+v", c)
	}
	return c
}

func TestSitiosSinDominioNoExisten(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	for _, p := range []string{"/equipo/jig/ajustes/sitio", "/ajustes/abrir-sitio?sitio=jig--equipo", "/ayuda/sitios", "/api/v1/projects/equipo/jig/site"} {
		if w := e.get(t, p); w.Code != http.StatusNotFound {
			t.Errorf("%s: %d", p, w.Code)
		}
	}
	if b := body(e.get(t, "/equipo/jig/ajustes")); strings.Contains(b, "/ajustes/sitio") {
		t.Error("sin dominio de sitios no hay pestaña")
	}
}

func TestSitioPublico(t *testing.T) {
	e := newSiteEnv(t, "public")
	w := e.visit("GET", siteTestHost, "/")
	expect(t, w, 200, "PORTADA")
	if h := w.Header(); h.Get("X-Content-Type-Options") != "nosniff" || h.Get("Referrer-Policy") == "" || h.Get("Set-Cookie") != "" {
		t.Errorf("cabeceras: %v", h)
	}
	if got := e.visit("GET", siteTestHost, "/estilo.css").Header().Get("Content-Type"); got != "text/css; charset=utf-8" {
		t.Errorf("tipo: %s", got)
	}
	expect(t, e.visit("GET", siteTestHost, "/no-existe"), 404, "MI-404")
	expect(t, e.visit("GET", sitePreview, "/"), 200, "PORTADA")
	expect(t, e.visit("GET", "ver99--jig--equipo.paginas.localhost", "/"), 404)
	// Fuera de la carpeta y archivos con punto.
	for _, p := range []string{"/.env", "/%2e%2e/%2e%2e/etc/passwd", "/a/%2e%2e/.env", "/%2eenv"} {
		if b := body(e.visit("GET", siteTestHost, p)); strings.Contains(b, "SECRETO") || strings.Contains(b, "root:") {
			t.Errorf("%s: %s", p, b)
		}
	}
	// Solo GET y HEAD, y ninguna ruta de jighub en el host del sitio.
	expect(t, e.visit("POST", siteTestHost, "/equipo/jig/ajustes/sitio/apagar", e.cookie), 405)
	for _, p := range []string{"/equipo/jig/ajustes/sitio", "/api/v1/user", "/ajustes/abrir-sitio?sitio=jig--equipo", "/entrar"} {
		expect(t, e.visit("GET", siteTestHost, p, e.cookie), 404, "MI-404")
	}
	// Y jighub no sirve sitios en su host.
	if w := e.get(t, "/404.html"); strings.Contains(body(w), "MI-404") {
		t.Error("el host de jighub no sirve archivos de sitios")
	}
	r := httptest.NewRequest("GET", "http://"+siteTestHost+"/estilo.css", nil)
	r.Header.Set("Service-Worker", "script")
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, r)
	expect(t, rec, 403)
}

func TestSitioDeUnProyectoRetiradoOApagado(t *testing.T) {
	e := newSiteEnv(t, "public")
	e.exec(t, `UPDATE projects SET jigd_doubt_ms = 1 WHERE slug = 'jig'`)
	if w := e.visit("GET", siteTestHost, "/"); w.Code == 200 {
		t.Error("un proyecto retirado no se sirve")
	}
	e.exec(t, `UPDATE projects SET jigd_doubt_ms = NULL, jigd_unlinked_name = 'viejo' WHERE slug = 'jig'`)
	if w := e.visit("GET", siteTestHost, "/"); w.Code == 200 {
		t.Error("un proyecto desligado de jig no se sirve")
	}
	expect(t, e.get(t, "/equipo/jig/ajustes/sitio"), 200, "retirado")
	e.exec(t, `UPDATE projects SET jigd_unlinked_name = NULL WHERE slug = 'jig'`)
	expect(t, e.visit("GET", siteTestHost, "/"), 200)

	// La administración lo apaga y no se vuelve a encender hasta que lo permita.
	e.exec(t, `UPDATE users SET is_instance_admin = true WHERE handle = 'ana'`)
	org, err := e.q.GetOrgBySlug(context.Background(), "equipo")
	if err != nil {
		t.Fatal(err)
	}
	p, err := e.q.GetProject(context.Background(), store.GetProjectParams{OrgID: org.ID, Slug: "jig"})
	if err != nil {
		t.Fatal(err)
	}
	expect(t, e.cpost(t, "/admin/sitios/"+p.ID.String()+"/apagar", url.Values{"motivo": {"engaño"}}), 303)
	if w := e.visit("GET", siteTestHost, "/"); w.Code == 200 {
		t.Error("apagado por la administración")
	}
	expect(t, e.cpost(t, "/equipo/jig/ajustes/sitio", url.Values{"carpeta": {""}, "publicar": {"verde"}}), 303)
	if w := e.visit("GET", siteTestHost, "/"); w.Code == 200 {
		t.Error("quien mantiene el proyecto no deshace el apagado")
	}
	expect(t, e.get(t, "/admin/sitios"), 200, "equipo/jig", "engaño")
	expect(t, e.cpost(t, "/admin/sitios/"+p.ID.String()+"/permitir", url.Values{}), 303)
	expect(t, e.cpost(t, "/equipo/jig/ajustes/sitio", url.Values{"carpeta": {""}, "publicar": {"verde"}}), 303)
	expect(t, e.visit("GET", siteTestHost, "/"), 200)
	// Apagarlo quien mantiene el proyecto no lo saca de la vista de la administración, que puede impedir que vuelva.
	expect(t, e.cpost(t, "/equipo/jig/ajustes/sitio/apagar", url.Values{}), 303)
	expect(t, e.get(t, "/admin/sitios"), 200, "equipo/jig", "/admin/sitios/"+p.ID.String()+"/apagar")
	expect(t, e.cpost(t, "/equipo/jig/ajustes/sitio", url.Values{"carpeta": {""}, "publicar": {"verde"}}), 303)
	// Una carpeta que no está en el tronco no se admite.
	expect(t, e.cpost(t, "/equipo/jig/ajustes/sitio", url.Values{"carpeta": {"no/esta"}, "publicar": {"verde"}}), 422, "no hay ninguna carpeta")
}

func TestSitioPrivado(t *testing.T) {
	e := newSiteEnv(t, "private")
	// Sin cookie del sitio se pasa por jighub; la sesión de jighub no vale en este host.
	for _, w := range []*httptest.ResponseRecorder{e.visit("GET", siteTestHost, "/"), e.visit("GET", siteTestHost, "/", e.cookie)} {
		if w.Code != http.StatusFound || !strings.HasPrefix(w.Header().Get("Location"), "http://localhost:8080/ajustes/abrir-sitio?") {
			t.Fatalf("sin pase: %d %s", w.Code, w.Header().Get("Location"))
		}
	}
	cookie := e.siteSession(t)
	w := e.visit("GET", siteTestHost, "/", cookie)
	expect(t, w, 200, "PORTADA")
	if got := w.Header().Get("Cache-Control"); got != "private, no-store" {
		t.Errorf("caché de un privado: %q", got)
	}
	// El pase y la cookie están atados a su host.
	pass, nonce := e.sitePass(t)
	expect(t, e.visit("GET", sitePreview, "/.jighub/entrar?pase="+pass, nonce), 403)
	if w := e.visit("GET", sitePreview, "/", cookie); w.Code == 200 {
		t.Error("la cookie no vale en otro host")
	}
	// Destino fuera del sitio: se va a la portada.
	back := e.visit("GET", siteTestHost, "/.jighub/entrar?a=%2F%2Fmalo.com&pase="+pass, nonce)
	if back.Code != 303 || back.Header().Get("Location") != "/" {
		t.Errorf("redirección abierta: %d %s", back.Code, back.Header().Get("Location"))
	}

	// Pases de otro proyecto, caducados o de otra clase, firmados con la clave buena.
	ctx := context.Background()
	org, err := e.q.GetOrgBySlug(ctx, "equipo")
	if err != nil {
		t.Fatal(err)
	}
	p, err := e.q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: "jig"})
	if err != nil {
		t.Fatal(err)
	}
	var user, session uuid.UUID
	if err := e.pl.QueryRow(ctx, `SELECT s.user_id, s.id FROM sessions s JOIN users u ON u.id = s.user_id WHERE u.handle = 'ana' LIMIT 1`).Scan(&user, &session); err != nil {
		t.Fatal(err)
	}
	good := sites.Claims{Host: "jig--equipo", Project: p.ID, User: user, Session: session, Browser: sites.Challenge(nonce.Value),
		Expires: time.Now().Add(time.Minute)}
	expect(t, e.visit("GET", siteTestHost, "/.jighub/entrar?pase="+e.srv.SiteSealForTest(sites.KindPass, good), nonce), 303)
	other, expired, stranger, loose := good, good, good, good
	loose.Browser = ""
	other.Project = uuid.New()
	expired.Expires = time.Now().Add(-time.Second)
	stranger.User = uuid.New()
	for name, pass := range map[string]string{
		"de otro proyecto": e.srv.SiteSealForTest(sites.KindPass, other),
		"caducado":         e.srv.SiteSealForTest(sites.KindPass, expired),
		"de otra persona":  e.srv.SiteSealForTest(sites.KindPass, stranger),
		"una cookie":       e.srv.SiteSealForTest(sites.KindCookie, good),
		"sin navegador":    e.srv.SiteSealForTest(sites.KindPass, loose),
	} {
		if w := e.visit("GET", siteTestHost, "/.jighub/entrar?pase="+pass, nonce); w.Code != http.StatusForbidden {
			t.Errorf("%s: %d", name, w.Code)
		}
	}

	// Otra persona que lo veía y deja de estar en la organización.
	bea, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "bea", DisplayName: "Bea"})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: org.ID, UserID: bea.ID, Role: "owner"}); err != nil {
		t.Fatal(err)
	}
	anaCookie := e.cookie
	e.sessionFor(t, bea.ID)
	beaSite := e.siteSession(t)
	expect(t, e.visit("GET", siteTestHost, "/", beaSite), 200)
	e.exec(t, `DELETE FROM org_members WHERE user_id = $1`, bea.ID)
	if w := e.visit("GET", siteTestHost, "/", beaSite); w.Code == 200 {
		t.Error("quien salió de la organización ya no abre el sitio")
	}
	_, noAccess := e.siteStart(t, siteTestHost)
	if w := e.get(t, noAccess); w.Code != http.StatusNotFound {
		t.Errorf("sin acceso no hay pase: %d", w.Code)
	}

	// Cerrada la sesión de jighub, la cookie del sitio deja de valer.
	e.exec(t, `DELETE FROM sessions WHERE user_id = $1`, user)
	if w := e.visit("GET", siteTestHost, "/", cookie); w.Code == 200 {
		t.Error("la sesión está cerrada")
	}
	e.cookie = anaCookie
	_, closed := e.siteStart(t, siteTestHost)
	if w := e.get(t, closed); w.Code == 200 {
		t.Error("sin sesión no hay pase")
	}
}

// Ataques al canje del pase: capturarlo y repetirlo, y dejar a otra persona con la sesión de quien manda el enlace.
func TestSitioPaseAtadoAlNavegador(t *testing.T) {
	e := newSiteEnv(t, "private")
	pass, nonce := e.sitePass(t)
	link := "/.jighub/entrar?a=%2F&pase=" + pass
	attacker, to := e.siteStart(t, siteTestHost)
	// La huella que viajó en la dirección de jighub no sirve de secreto.
	u, err := url.Parse("http://localhost:8080" + to)
	if err != nil {
		t.Fatal(err)
	}
	seen := &http.Cookie{Name: siteNonceName, Value: sites.Challenge(nonce.Value)}
	for name, cookies := range map[string][]*http.Cookie{
		"capturado, sin cookie":            nil,
		"con el secreto de otro navegador": {attacker},
		"con la huella de la dirección":    {seen},
		"con la sesión de jighub":          {e.cookie},
	} {
		w := e.visit("GET", siteTestHost, link, cookies...)
		if w.Code != http.StatusForbidden || siteSetCookie(w, siteName) != nil {
			t.Errorf("%s: %d %v", name, w.Code, w.Result().Cookies())
		}
	}
	if u.Query().Get("n") == attacker.Value {
		t.Error("la dirección lleva el secreto")
	}
	// Login CSRF: el enlace del atacante, abierto en el navegador de la víctima (que tiene su propio secreto), no abre nada.
	mine, _ := e.sitePass(t)
	if w := e.visit("GET", siteTestHost, "/.jighub/entrar?pase="+mine, attacker); w.Code != http.StatusForbidden || siteSetCookie(w, siteName) != nil {
		t.Errorf("pase ajeno: %d", w.Code)
	}
	// El navegador que lo pidió sí; y conserva su secreto si vuelve a llegar sin sesión.
	expect(t, e.visit("GET", siteTestHost, link, nonce), 303)
	if c := siteSetCookie(e.visit("GET", siteTestHost, "/", nonce), siteNonceName); c == nil || c.Value != nonce.Value {
		t.Errorf("dos pestañas no se pisan: %+v", c)
	}
	// Sin huella, o con una mal formada, jighub no da pase: manda antes al host del sitio.
	for _, n := range []string{"", "corta", strings.Repeat("a", 42) + "%7C"} {
		w := e.get(t, "/ajustes/abrir-sitio?sitio=jig--equipo&a=%2Fx&n="+n)
		if w.Code != http.StatusFound || w.Header().Get("Location") != "http://"+siteTestHost+"/x" {
			t.Errorf("n=%q: %d %s", n, w.Code, w.Header().Get("Location"))
		}
	}
	// Ni manda fuera con un sitio que no es una etiqueta.
	for _, bad := range []string{"", "malo.com%2F", "a.b", "malo.com%23"} {
		if w := e.get(t, "/ajustes/abrir-sitio?sitio="+bad+"&a=%2F"); w.Code != http.StatusNotFound {
			t.Errorf("sitio=%q: %d %s", bad, w.Code, w.Header().Get("Location"))
		}
	}
}

// La ruta de canje sin un pase que valga contesta igual haya sitio o no: no sirve para adivinar qué proyectos existen.
func TestSitioEntrarNoDiceSiExiste(t *testing.T) {
	e := newSiteEnv(t, "private")
	const none = "no-existe--equipo.paginas.localhost"
	probe := func(host, target string) string {
		w := e.visit("GET", host, target)
		h := w.Header()
		return fmt.Sprint(w.Code, h.Get("Cache-Control"), h.Get("Content-Type"), h.Get("Location"), len(w.Result().Cookies()), body(w))
	}
	for _, target := range []string{"/.jighub/entrar", "/.jighub/entrar?pase=x.y&a=%2F"} {
		private := probe(siteTestHost, target)
		if !strings.HasPrefix(private, "403") {
			t.Errorf("%s: %s", target, private)
		}
		if got := probe(none, target); got != private {
			t.Errorf("%s distingue lo que no existe:\n%s\n%s", target, private, got)
		}
		e.exec(t, `UPDATE projects SET visibility = 'public' WHERE slug = 'jig'`)
		if got := probe(siteTestHost, target); got != private {
			t.Errorf("%s en un público: %s", target, got)
		}
		e.exec(t, `UPDATE projects SET visibility = 'private' WHERE slug = 'jig'`)
		e.exec(t, `UPDATE project_sites SET enabled = false`)
		if got := probe(siteTestHost, target); got != private {
			t.Errorf("%s apagado: %s", target, got)
		}
		e.exec(t, `UPDATE project_sites SET enabled = true`)
	}
}

// El tope por sitio no lo gasta quien no puede verlo.
func TestSitioTopeNoLoAgotaUnExtraño(t *testing.T) {
	e := newSiteEnv(t, "private")
	e.srv.SiteLimitForTest(2)
	cookie := e.siteSession(t)
	for range 10 {
		e.visit("GET", siteTestHost, "/")
		e.visit("GET", siteTestHost, "/.jighub/entrar?pase=x.y")
		e.visit("GET", siteTestHost, "/", &http.Cookie{Name: siteName, Value: "falsa.firma"})
	}
	expect(t, e.visit("GET", siteTestHost, "/", cookie), 200, "PORTADA")
	expect(t, e.visit("GET", siteTestHost, "/", cookie), 200)
	expect(t, e.visit("GET", siteTestHost, "/", cookie), 429)
}

// Por HTTP fuera de *.localhost el navegador no guarda las cookies del sitio: se dice en vez de dar vueltas.
func TestSitioPrivadoSinHTTPSNoDaVueltas(t *testing.T) {
	e := newSiteEnv(t, "private", func(c *config.Config) { c.SitesDomain = "paginas.test" })
	_, to := e.siteStart(t, "jig--equipo.paginas.test")
	expect(t, e.get(t, to), 403, "Hace falta HTTPS")
}

func TestSitioConJigCaidoNoAdmiteCualquierCarpeta(t *testing.T) {
	e := newEnv(t, withSitesDomain)
	e.login(t)
	expect(t, e.get(t, "/equipo/jig/ajustes"), 200)
	lastJigd.mu.Lock()
	lastJigd.down = true
	lastJigd.mu.Unlock()
	e.srv.ForgetJigForTest()
	w := e.cpost(t, "/equipo/jig/ajustes/sitio", url.Values{"carpeta": {"no/comprobada"}, "publicar": {"verde"}})
	expect(t, w, 422, "no responde")
	var n int
	if err := e.pl.QueryRow(context.Background(), `SELECT count(*) FROM project_sites`).Scan(&n); err != nil || n != 0 {
		t.Fatal("se guardó sin comprobar", n, err)
	}
}

var scriptNonce = regexp.MustCompile(`nonce="[^"]*"`)

// Ataque: a un miembro frenado por la política de dos pasos, preguntar por un sitio que existe y por uno que no le da lo mismo.
func TestSitioFrenadoPorDosPasosNoDiceSiExiste(t *testing.T) {
	e := newSiteEnv(t, "private")
	ctx := context.Background()
	org, err := e.q.GetOrgBySlug(ctx, "equipo")
	if err != nil {
		t.Fatal(err)
	}
	beto, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "beto", DisplayName: "Beto"})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: org.ID, UserID: beto.ID, Role: "contributor"}); err != nil {
		t.Fatal(err)
	}
	ana := e.cookie
	e.exec(t, `UPDATE organizations SET require_strong_auth = true WHERE id = $1`, org.ID)
	e.sessionFor(t, beto.ID)

	challenge := sites.Challenge(sites.NewNonce())
	open := func(host string) (int, string) {
		w := e.get(t, "/ajustes/abrir-sitio?"+url.Values{"sitio": {host}, "a": {"/"}, "n": {challenge}}.Encode())
		if w.Header().Get("HX-Redirect") != "" || strings.Contains(w.Body.String(), "/.jighub/entrar") {
			t.Fatalf("%s: no hay pase para quien está frenado", host)
		}
		// Lo único que puede cambiar es lo que escribió quien pregunta y el nonce de la CSP, uno por petición.
		page := scriptNonce.ReplaceAllString(w.Body.String(), `nonce=""`)
		return w.Code, strings.ReplaceAll(page, host, "SITIO")
	}

	existing, none := "jig--equipo", "nada--equipo"
	code, page := open(existing)
	if code != http.StatusForbidden || !strings.Contains(page, "Esta organización exige verificación en dos pasos") {
		t.Fatalf("existente: %d %.300s", code, page)
	}
	if c, b := open(none); c != code || b != page {
		t.Fatalf("inexistente: %d, distinto del existente (%d)", c, code)
	}
	if c, b := open("ver3--" + none); c != code || !strings.Contains(b, "exige verificación en dos pasos") {
		t.Fatalf("vista previa inexistente: %d", c)
	}

	// La etiqueta recortada no nombra la organización: el mismo 404 haya sitio o no.
	var project uuid.UUID
	if err := e.pl.QueryRow(ctx, `SELECT id FROM projects WHERE slug = 'jig'`).Scan(&project); err != nil {
		t.Fatal(err)
	}
	// Un proyecto llamado «ver3» se confundiría con una vista previa: lleva la etiqueta recortada de verdad.
	trimmed := sites.Label("equipo", "ver3", project)
	e.exec(t, `UPDATE projects SET slug = 'ver3' WHERE id = $1`, project)
	e.exec(t, `UPDATE project_sites SET label = $1 WHERE project_id = $2`, trimmed, project)
	codeHashed, bodyHashed := open(trimmed)
	codeNone, bodyNone := open(sites.Label("equipo", "ver4", uuid.New()))
	if codeHashed != http.StatusNotFound || codeNone != codeHashed || bodyNone != bodyHashed {
		t.Fatalf("etiqueta recortada: %d y %d", codeHashed, codeNone)
	}
	// Control: sin la política, ese sitio sí existe y da pase; el 404 de arriba lo puso ella.
	e.exec(t, `UPDATE organizations SET require_strong_auth = false WHERE id = $1`, org.ID)
	e.cookie = ana
	expect(t, e.get(t, "/ajustes/abrir-sitio?"+url.Values{"sitio": {trimmed}, "a": {"/"}, "n": {challenge}}.Encode()), 200, "/.jighub/entrar")
}
