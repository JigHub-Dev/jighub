package web_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"jighub/internal/config"
	"jighub/internal/web"
)

// nube devuelve un visitante sin cuenta contra una instalación en modo nube con un proyecto público en la galería.
func nube(t *testing.T, opts ...func(*config.Config)) *env {
	t.Helper()
	e := newEnv(t)
	seedGaleria(t, e)
	cfg := config.Config{Mode: config.ModeCloud, BaseURL: "https://jighub.ejemplo.dev", OrgSlug: "equipo", OrgName: "Equipo", OrgPublic: true, DataDir: t.TempDir()}
	for _, o := range opts {
		o(&cfg)
	}
	srv, err := web.New(context.Background(), cfg, e.pl, fakeJigd(t, t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	return &env{h: srv.Handler(), q: e.q}
}

func TestPortadaEnNubeSinSesion(t *testing.T) {
	anon := nube(t, func(c *config.Config) { c.Signup = "open" })
	b := expect(t, anon.get(t, "/"), 200, "data-portada", `href="/registro"`, "sus datos o su documentación", `href="/?orden=movimiento"`)
	nada(t, "portada sin jig", b, "install.sh", "jig login", "Usar mi invitación")
	gal := expect(t, anon.get(t, "/?orden=movimiento"), 200, `href="/equipo/jig/"`)
	nada(t, "galería en la nube", gal, "data-portada")
}

func TestPortadaConInvitacion(t *testing.T) {
	anon := nube(t)
	expect(t, anon.get(t, "/"), 200, "Usar mi invitación", "Entra en jighub.")
}

func TestPortadaDeJigPideInterruptorYDireccion(t *testing.T) {
	publico := func(c *config.Config) { c.JigdPublicURL = "https://jigd.ejemplo.dev" }
	on := func(c *config.Config) { c.LandingJig = true }
	for _, anon := range []*env{nube(t, publico), nube(t, on)} {
		nada(t, "portada sin jig", expect(t, anon.get(t, "/"), 200, "data-portada"), "jig login")
	}
	expect(t, nube(t, publico, on).get(t, "/"), 200, "jig login https://jigd.ejemplo.dev", "jig land", "https://jighub.ejemplo.dev/install.sh")
}

func TestPortadaNoSaleEnUnaInstalacionPropia(t *testing.T) {
	e := newEnv(t)
	seedGaleria(t, e)
	anon := &env{h: e.h, q: e.q}
	nada(t, "/ en modo single", expect(t, anon.get(t, "/"), 200), "data-portada")
}

// Desde una página de la app, htmx solo cambiaría el <body> y la portada saldría sin su CSS.
func TestPortadaDesdeOtraPaginaSeAbreEntera(t *testing.T) {
	anon := nube(t)
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	r.Header.Set("HX-Request", "true")
	r.Header.Set("HX-Boosted", "true")
	w := httptest.NewRecorder()
	anon.h.ServeHTTP(w, r)
	if w.Code != 200 || w.Header().Get("HX-Redirect") != "/" || w.Body.Len() != 0 {
		t.Fatalf("código %d, HX-Redirect %q, %d bytes", w.Code, w.Header().Get("HX-Redirect"), w.Body.Len())
	}
}
