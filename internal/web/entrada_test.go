package web_test

// Leer junto lo que se pregunta al entrar no cambia a quién se deja pasar: cada tipo de visitante recibe lo mismo con la
// lectura por adelantado y sin ella.

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"testing"

	"jighub/internal/db"
)

var cambiaSolo = regexp.MustCompile(`nonce="[^"]*"|name="csrf[^"]*" value="[^"]*"|datetime="[^"]*"|hace [^<"]*|"request_id":"[0-9a-f]*"`)

func TestLeerJuntoNoCambiaLasRespuestas(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	e.login(t)
	if w := e.cpost(t, "/equipo/jig/issues", url.Values{"titulo": {"Una"}, "texto": {"cuerpo"}}); w.Code != http.StatusSeeOther {
		t.Fatalf("crear issue: %d", w.Code)
	}
	token := tokenRe.FindString(expect(t, e.cpost(t, "/ajustes/tokens", url.Values{"nombre": {"CLI"}, "dias": {"30"},
		"permiso": {"project.read", "org.read"}, "alcance": {"todos"}}), 200, "Token «CLI»"))
	ana, org := mustUser(t, e, "ana"), mustOrg(t, e)
	dueña := e.cookie
	alta := func(handle string) *http.Cookie {
		if _, err := e.pl.Exec(ctx, `INSERT INTO users (handle, display_name) VALUES ($1, $1)`, handle); err != nil {
			t.Fatal(err)
		}
		e.sessionFor(t, mustUser(t, e, handle).ID)
		return e.cookie
	}
	lector, ajeno := alta("leo"), alta("eva")
	e.lectorDeJig(t, mustUser(t, e, "leo").ID)
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := e.pl.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}

	paginas := []string{"/", "/equipo", "/equipo/jig/", "/equipo/jig/issues", "/equipo/jig/issues/1", "/avisos", "/orgs/equipo/miembros",
		"/equipo/nada/"}
	api := []string{"/api/v1/projects/equipo/jig", "/api/v1/projects/equipo/jig/issues"} // solo con token: con cookie no hay API
	pide := func(path string, c *http.Cookie, bearer string) (int, string) {
		r := httptest.NewRequest(http.MethodGet, "http://localhost:8080"+path, nil)
		if c != nil {
			r.AddCookie(c)
		}
		if bearer != "" {
			r.Header.Set("Authorization", "Bearer "+bearer)
		}
		w := httptest.NewRecorder()
		e.h.ServeHTTP(w, r)
		return w.Code, w.Header().Get("Location") + "\n" + cambiaSolo.ReplaceAllString(w.Body.String(), "")
	}
	codigos := map[string]map[int]bool{}
	compara := func(estado string) {
		t.Helper()
		for quien, v := range map[string]struct {
			c      *http.Cookie
			bearer string
		}{"nadie": {}, "dueña": {c: dueña}, "lector": {c: lector}, "ajeno": {c: ajeno}, "token": {bearer: token}} {
			rutas := paginas
			if v.bearer != "" {
				rutas = api
			}
			for _, p := range rutas {
				pide(p, v.c, v.bearer) // lo que solo pasa la primera vez
				db.SinAdelantar.Store(true)
				codigoAntes, antes := pide(p, v.c, v.bearer)
				db.SinAdelantar.Store(false)
				codigo, despues := pide(p, v.c, v.bearer)
				if codigo != codigoAntes || despues != antes {
					t.Errorf("%s, %s en %s: antes %d, ahora %d (o cambia la página)", estado, quien, p, codigoAntes, codigo)
				}
				if codigos[estado] == nil {
					codigos[estado] = map[int]bool{}
				}
				codigos[estado][codigo] = true
			}
		}
	}

	compara("sin reglas")
	exec(`UPDATE organizations SET private = true WHERE id = $1`, org.ID)
	compara("organización privada")

	exec(`UPDATE organizations SET require_strong_auth = true WHERE id = $1`, org.ID)
	compara("exige dos pasos")
	exec(`UPDATE organizations SET require_strong_auth = false, require_sso = true WHERE id = $1`, org.ID)
	compara("exige SSO")
	verificarSSO(t, e, ana.ID, org.ID, nil)
	compara("exige SSO y la dueña entró con él")
	exec(`UPDATE organizations SET require_sso = false, session_max_hours = 2 WHERE id = $1`, org.ID)
	exec(`UPDATE sessions SET confirmed_at = now() - interval '3 hours', sso_at = NULL, sso_connection_id = NULL, created_at = now() - interval '3 hours'`)
	compara("sesión más vieja de lo que admite")
	exec(`UPDATE organizations SET session_max_hours = 0 WHERE id = $1`, org.ID)

	exec(`INSERT INTO org_networks (org_id, cidrs) VALUES ($1, ARRAY['10.0.0.0/8'])`, org.ID)
	compara("fuera de las redes")
	exec(`DELETE FROM org_networks`)

	exec(`UPDATE users SET disabled_at = now() WHERE handle IN ('leo', 'ana')`)
	compara("cuentas suspendidas")

	// La prueba tiene que haber visto pasar y frenar: si todo respondiera igual de mal, comparar no diría nada.
	for _, estado := range []string{"sin reglas", "exige SSO", "fuera de las redes"} {
		if !codigos[estado][200] || len(codigos[estado]) < 2 {
			t.Errorf("%s: solo salieron %v", estado, codigos[estado])
		}
	}
}
