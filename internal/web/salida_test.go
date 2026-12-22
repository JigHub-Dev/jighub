package web_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"jighub/internal/auth"
	"jighub/internal/config"
	"jighub/internal/dbtest"
	"jighub/internal/store"
	"jighub/internal/web"
)

// salida lee a dónde manda una respuesta a un formulario que sale de jighub. No puede ser una redirección: form-action 'self'
// hace que Chromium la corte sin decir nada en la página (docs/DECISIONES.md, 2026-12-21).
func salida(t *testing.T, w *httptest.ResponseRecorder) string {
	t.Helper()
	to, ok := strings.CutPrefix(w.Header().Get("Refresh"), "0;url=")
	if w.Code != http.StatusOK || !ok || w.Header().Get("Location") != "" {
		t.Fatalf("un formulario que sale del sitio contesta con la página de salida: %d, Refresh %q, Location %q", w.Code, w.Header().Get("Refresh"), w.Header().Get("Location"))
	}
	if csp := w.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "form-action 'self';") {
		t.Errorf("la política no se amplía: %s", csp)
	}
	if !strings.Contains(w.Body.String(), "Continuar") || w.Header().Get("Cache-Control") != "no-store" {
		t.Error("la página de salida lleva el enlace por si no sigue sola, y no se guarda")
	}
	return to
}

// Vincular GitHub es un formulario que termina en github.com.
func TestVincularProveedorSaleSinRedirigirElFormulario(t *testing.T) {
	pool := dbtest.Pool(t)
	cfg := config.Config{Mode: config.ModeSingle, BaseURL: origin, OrgSlug: "equipo", OrgName: "Equipo", OrgPublic: true, SyncAll: true, DataDir: t.TempDir(),
		GitHub: config.OAuthApp{ClientID: "cid", ClientSecret: "sec"}, Signup: "invite", JigdAudiences: []string{"jigd"}}
	srv, err := web.New(context.Background(), cfg, pool, fakeJigd(t, t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	srv.Bootstrap(context.Background())
	svc, _ := auth.New(pool, store.New(pool), cfg.BaseURL, false)
	e := &env{srv: srv, h: srv.Handler(), service: svc, q: store.New(pool), pl: pool}
	e.login(t)
	if to := salida(t, e.cpost(t, "/ajustes/seguridad/vincular/github", url.Values{})); !strings.HasPrefix(to, "https://github.com/login/oauth/authorize?") {
		t.Errorf("sale hacia GitHub: %s", to)
	}
}

// Una organización privada no se ve desde fuera: ni buscando por el dominio del correo ni en las vueltas que fallan aparece su
// nombre, en el cuerpo, las cabeceras, las cookies o las direcciones.
func TestSSONoNombraLaOrganizacionAntesDeEntrar(t *testing.T) {
	e := newSSOEnv(t)
	e.arm(t)
	ctx := context.Background()
	if _, err := e.pl.Exec(ctx, `UPDATE organizations SET private = true, slug = 'qx-oculta', name = 'Zyx Reservada' WHERE slug = 'equipo'`); err != nil {
		t.Fatal(err)
	}
	mudo := func(label string, w *httptest.ResponseRecorder) {
		t.Helper()
		all := w.Body.String()
		for k, vs := range w.Header() {
			all += "\n" + k + ": " + strings.Join(vs, " ")
		}
		if dec, err := url.QueryUnescape(all); err == nil {
			all += dec
		}
		for _, name := range []string{"qx-oculta", "Zyx Reservada"} {
			if strings.Contains(all, name) {
				t.Errorf("%s nombra la organización (%s)", label, name)
			}
		}
	}
	find := e.do(t, "POST", "/sso/entrar", url.Values{"correo": {"nuevo@empresa.test"}})
	mudo("buscar por dominio", find)
	au, err := url.Parse(salida(t, find))
	if err != nil || au.Query().Get("redirect_uri") != origin+"/sso/"+ssoRef+"/callback" {
		t.Fatalf("el retorno va por el identificador opaco: %v %s", err, au.Query().Get("redirect_uri"))
	}
	cer := cookieOf(find, "jighub_ceremonia")
	back := e.do(t, "GET", "/sso/"+ssoRef+"/callback?error=access_denied&state="+au.Query().Get("state"), nil, cer)
	mudo("el proveedor no autoriza", back)
	mudo("la pantalla de después", e.flashGet(t, back, "/entrar"))

	// Alguien con cuenta pero de fuera: su vuelta fallida no lleva a una dirección de la organización.
	fuera, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "fuera", DisplayName: "De fuera"})
	if err != nil {
		t.Fatal(err)
	}
	e.sessionFor(t, fuera.ID)
	ses := e.cookie
	ask := e.do(t, "POST", "/sso/entrar", url.Values{"correo": {"fuera@empresa.test"}}, ses)
	expect(t, ask, http.StatusOK, "la organización del dominio empresa.test", "podrá entrar en tu cuenta")
	mudo("la pantalla de vincular", ask)
	find = e.do(t, "POST", "/sso/entrar", url.Values{"correo": {"fuera@empresa.test"}, "vincular": {"si"}, "cuenta": {fuera.ID.String()}}, ses)
	au, _ = url.Parse(salida(t, find))
	back = e.do(t, "GET", "/sso/"+ssoRef+"/callback?error=access_denied&state="+au.Query().Get("state"), nil, ses, cookieOf(find, "jighub_ceremonia"))
	if back.Code != http.StatusSeeOther || back.Header().Get("Location") != "/ajustes/seguridad" {
		t.Errorf("de fuera, la vuelta fallida va a sus formas de entrar: %d %s", back.Code, back.Header().Get("Location"))
	}
	mudo("vuelta fallida de alguien de fuera", back)

	// El nombre corto ya no abre ninguna ruta de entrada.
	for _, p := range []string{"/sso/qx-oculta/entrar", "/sso/qx-oculta/callback", "/sso/qx-oculta/saml/metadata"} {
		expect(t, e.do(t, "GET", p, nil), 404)
	}
}

// La clave de la dirección de entrada se cambia desde los ajustes, confirmando quién eres: la anterior deja de abrir nada.
func TestSSOClaveDeEntradaSeRota(t *testing.T) {
	e := newSSOEnv(t)
	e.arm(t)
	e.activarTOTP(t) // sin ningún factor no habría nada con qué confirmar
	ana := e.cookie
	entry := func() string {
		t.Helper()
		b := expect(t, e.get(t, "/orgs/equipo/seguridad/sso"), 200, "Cambiar la clave")
		_, after, ok := strings.Cut(b, origin+"/sso/"+ssoRef+"/entrar?clave=")
		if !ok || len(after) < 32 {
			t.Fatal("la pantalla no muestra la dirección de entrada con su clave")
		}
		return "/sso/" + ssoRef + "/entrar?clave=" + after[:32]
	}
	old := entry()
	e.sql(t, `UPDATE organizations SET private = true WHERE slug = 'equipo'`)

	const rotar = "/orgs/equipo/seguridad/sso/clave/rotar"
	e.cookie = e.sesionSinConfirmar(t, "ana")
	expect(t, e.cpost(t, rotar, url.Values{}), 200, pideConfirmar)
	if e.cuenta(t, `SELECT sso_key_gen FROM organizations WHERE slug = 'equipo'`) != 0 {
		t.Fatal("sin confirmar no se cambia la clave")
	}
	e.cookie = ana
	expect(t, e.cpost(t, rotar, url.Values{}), 303)
	nueva := entry()
	if nueva == old {
		t.Fatal("la clave no cambió")
	}
	expect(t, e.do(t, "GET", old, nil), 404)
	if w := e.do(t, "GET", nueva, nil); w.Code != http.StatusSeeOther || !strings.HasPrefix(w.Header().Get("Location"), e.idp.Issuer()+"/authorize?") {
		t.Errorf("la dirección nueva abre la entrada: %d %s", w.Code, w.Header().Get("Location"))
	}
	if e.audited(t, "sso.entry_key.rotated") != 1 {
		t.Error("cambiar la clave se audita")
	}
}
