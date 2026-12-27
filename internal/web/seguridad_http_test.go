package web_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"

	"jighub/internal/auth"
	"jighub/internal/config"
	"jighub/internal/dbtest"
	"jighub/internal/store"
	"jighub/internal/web"
)

const tlsOrigin = "https://jighub.test"

// newEnvTLS arma una instalación publicada por https (como en producción), con contacto de seguridad.
func newEnvTLS(t *testing.T) *env {
	t.Helper()
	pool := dbtest.Pool(t)
	cfg := config.Config{Mode: config.ModeSingle, BaseURL: tlsOrigin, OrgSlug: "equipo", OrgName: "Equipo", OrgPublic: true, SyncAll: true, DataDir: t.TempDir(), SecurityContact: "seguridad@jighub.test"}
	srv, err := web.New(context.Background(), cfg, pool, fakeJigd(t, t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	srv.Bootstrap(context.Background())
	q := store.New(pool)
	svc, _ := auth.New(pool, q, cfg.BaseURL, true)
	return &env{srv: srv, h: srv.Handler(), service: svc, q: q, pl: pool}
}

func (e *env) loginTLS(t *testing.T) []*http.Cookie {
	t.Helper()
	ctx := context.Background()
	u, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "ana", DisplayName: "Ana"})
	if err != nil {
		t.Fatal(err)
	}
	org, _ := e.q.GetOrgBySlug(ctx, "equipo")
	if err := e.q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: org.ID, UserID: u.ID, Role: "owner"}); err != nil {
		t.Fatal(err)
	}
	link, err := e.service.RecoveryLink(ctx, tlsOrigin)
	if err != nil {
		t.Fatal(err)
	}
	w := e.useLink(t, link)
	for _, c := range w.Result().Cookies() {
		if c.Name == auth.CookieName {
			e.cookie = c
		}
	}
	if e.cookie == nil {
		t.Fatalf("la recuperación no abrió sesión: %d", w.Code)
	}
	return w.Result().Cookies()
}

// Toda escritura pasa por la comprobación de origen, con o sin sesión, en cualquier ruta y con cualquier método de escritura.
func TestCSRFEveryWriteIsChecked(t *testing.T) {
	e := newEnvTLS(t)
	e.loginTLS(t)
	paths := []string{
		"/entrar/inicio", "/registro/fin", "/salir", "/avisos/todo-hecho", "/ajustes", "/orgs",
		"/equipo/jig/cambio/1/comentarios", "/equipo/jig/propuestas", "/equipo/jig/etiquetas", "/equipo/jig/vista-previa",
		"/equipo/jig/issues", "/oauth/ruta-que-no-existe", "/ruta/que/no/existe",
	}
	attacks := []struct {
		name string
		hdr  map[string]string
	}{
		{"Origin ajeno", map[string]string{"Origin": "https://evil.example"}},
		{"Origin null (iframe con sandbox)", map[string]string{"Origin": "null"}},
		{"Origin http del mismo host", map[string]string{"Origin": "http://jighub.test"}},
		{"Origin de un subdominio", map[string]string{"Origin": "https://evil.jighub.test"}},
		{"sin Origin, Sec-Fetch-Site cross-site", map[string]string{"Sec-Fetch-Site": "cross-site"}},
		{"sin Origin, Sec-Fetch-Site same-site", map[string]string{"Sec-Fetch-Site": "same-site"}},
		{"sin Origin ni Sec-Fetch-Site", nil},
	}
	for _, m := range []string{http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete} {
		for _, p := range paths {
			for _, a := range attacks {
				r := httptest.NewRequest(m, tlsOrigin+p, strings.NewReader("x=1"))
				r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
				r.AddCookie(e.cookie) // el navegador de la víctima la adjuntaría
				for k, v := range a.hdr {
					r.Header.Set(k, v)
				}
				w := httptest.NewRecorder()
				e.h.ServeHTTP(w, r)
				if w.Code != http.StatusForbidden {
					t.Errorf("%s %s con %s: %d, esperaba 403", m, p, a.name, w.Code)
				}
			}
		}
	}
	// Con el origen propio (o una petición iniciada por la persona, Sec-Fetch-Site: same-origin/none) ya no es 403.
	for _, hdr := range []map[string]string{{"Origin": tlsOrigin}, {"Sec-Fetch-Site": "same-origin"}, {"Sec-Fetch-Site": "none"}} {
		r := httptest.NewRequest(http.MethodPost, tlsOrigin+"/ruta/que/no/existe", nil)
		for k, v := range hdr {
			r.Header.Set(k, v)
		}
		w := httptest.NewRecorder()
		e.h.ServeHTTP(w, r)
		if w.Code == http.StatusForbidden {
			t.Errorf("%v no debería rechazarse", hdr)
		}
	}
}

// La API queda fuera de la comprobación de origen porque nunca acepta la cookie de sesión: sin Bearer no hace nada.
func TestAPIIgnoresSessionCookie(t *testing.T) {
	e := newEnvTLS(t)
	e.loginTLS(t)
	for _, p := range []string{"/api/v1/projects/equipo/jig/proposals", "/api/v1/user"} {
		for _, m := range []string{http.MethodPost, http.MethodGet} {
			r := httptest.NewRequest(m, tlsOrigin+p, strings.NewReader(`{"title":"x"}`))
			r.Header.Set("Origin", "https://evil.example")
			r.AddCookie(e.cookie)
			w := httptest.NewRecorder()
			e.h.ServeHTTP(w, r)
			if m == http.MethodGet && p == "/api/v1/projects/equipo/jig/proposals" {
				continue // lectura pública de proyectos públicos: no depende de la cookie
			}
			if w.Code != http.StatusUnauthorized && w.Code != http.StatusNotFound && w.Code != http.StatusMethodNotAllowed {
				t.Errorf("%s %s con cookie y sin Bearer: %d", m, p, w.Code)
			}
		}
	}
}

func TestSessionCookieFlags(t *testing.T) {
	e := newEnvTLS(t)
	cookies := e.loginTLS(t)
	var n int
	for _, c := range cookies {
		n++
		if !c.HttpOnly || !c.Secure || c.SameSite != http.SameSiteLaxMode || c.Path != "/" {
			t.Errorf("cookie %s: HttpOnly=%v Secure=%v SameSite=%v Path=%q", c.Name, c.HttpOnly, c.Secure, c.SameSite, c.Path)
		}
	}
	if n == 0 {
		t.Fatal("no salió ninguna cookie")
	}
	// La cookie de la ceremonia de passkey también.
	r := httptest.NewRequest(http.MethodPost, tlsOrigin+"/entrar/inicio", strings.NewReader("{}"))
	r.Header.Set("Origin", tlsOrigin)
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, r)
	var found bool
	for _, c := range w.Result().Cookies() {
		found = true
		if !c.HttpOnly || !c.Secure || c.SameSite != http.SameSiteLaxMode {
			t.Errorf("cookie de ceremonia %s sin banderas: %+v", c.Name, c)
		}
	}
	if !found {
		t.Logf("la ceremonia no puso cookie (%d)", w.Code)
	}
}

func TestHardeningThroughFullStack(t *testing.T) {
	e := newEnvTLS(t)
	get := func(path string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodGet, tlsOrigin+path, nil)
		r.RemoteAddr = "203.0.113.9:4000"
		w := httptest.NewRecorder()
		e.h.ServeHTTP(w, r)
		return w
	}
	w := get("/entrar")
	for k, v := range map[string]string{
		"Strict-Transport-Security":    "max-age=31536000; includeSubDomains",
		"Cross-Origin-Opener-Policy":   "same-origin",
		"Cross-Origin-Resource-Policy": "same-origin",
		"Cache-Control":                "no-store",
	} {
		if w.Header().Get(k) != v {
			t.Errorf("/entrar %s = %q, esperaba %q", k, w.Header().Get(k), v)
		}
	}
	w = get("/.well-known/jwks.json")
	if w.Code != 200 || w.Header().Get("Cross-Origin-Resource-Policy") != "cross-origin" || w.Header().Get("Cache-Control") == "no-store" {
		t.Errorf("jwks: %d CORP=%q CC=%q", w.Code, w.Header().Get("Cross-Origin-Resource-Policy"), w.Header().Get("Cache-Control"))
	}
	w = get("/.well-known/security.txt")
	if w.Code != 200 || !strings.Contains(w.Body.String(), "Contact: mailto:seguridad@jighub.test") {
		t.Errorf("security.txt: %d %q", w.Code, w.Body.String())
	}
	w = get("/static/app.css")
	if cc := w.Header().Get("Cache-Control"); strings.Contains(cc, "no-store") {
		t.Errorf("/static no debe ser no-store: %q", cc)
	}
	// Sin JIGHUB_SECURITY_CONTACT no hay security.txt.
	plain := newEnv(t)
	r := httptest.NewRequest(http.MethodGet, "http://localhost:8080/.well-known/security.txt", nil)
	pw := httptest.NewRecorder()
	plain.h.ServeHTTP(pw, r)
	if pw.Code == 200 {
		t.Errorf("sin contacto no debe servirse: %d", pw.Code)
	}
}

func TestGlobalRateLimitThroughFullStack(t *testing.T) {
	e := newEnv(t, func(c *config.Config) { c.TrustedProxies = []netip.Prefix{netip.MustParsePrefix("172.18.0.2/32")} })
	do := func(path, remote, xff string) int {
		r := httptest.NewRequest(http.MethodGet, "http://localhost:8080"+path, nil)
		r.RemoteAddr = remote
		if xff != "" {
			r.Header.Set("X-Forwarded-For", xff)
		}
		w := httptest.NewRecorder()
		e.h.ServeHTTP(w, r)
		if w.Code == http.StatusTooManyRequests && w.Header().Get("Retry-After") == "" {
			t.Error("429 sin Retry-After")
		}
		return w.Code
	}
	for i := 0; i < 600; i++ {
		if c := do("/robots.txt", "203.0.113.9:1", ""); c != 200 {
			t.Fatalf("petición %d: %d", i+1, c)
		}
	}
	if c := do("/robots.txt", "203.0.113.9:1", ""); c != http.StatusTooManyRequests {
		t.Fatalf("la 601 debe dar 429: %d", c)
	}
	if c := do("/salud", "203.0.113.9:1", ""); c != 200 {
		t.Fatalf("/salud no cuenta: %d", c)
	}
	if c := do("/robots.txt", "172.18.0.2:1", "198.51.100.77"); c != 200 {
		t.Fatalf("otra persona detrás del proxy: %d", c)
	}
	// La agotada no consigue cupo nuevo diciendo ser otra: no es el proxy declarado.
	if c := do("/robots.txt", "203.0.113.9:1", "198.51.100.78"); c != http.StatusTooManyRequests {
		t.Fatalf("X-Forwarded-For de quien no es el proxy: %d", c)
	}
}
