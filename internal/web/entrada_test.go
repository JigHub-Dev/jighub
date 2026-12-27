package web_test

// Leer junto lo que se pregunta al entrar no cambia a quién se deja pasar: cada tipo de visitante recibe lo mismo con la
// lectura por adelantado y sin ella.

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"jighub/internal/config"
	"jighub/internal/db"
)

var cambiaSolo = regexp.MustCompile(`nonce="[^"]*"|name="csrf[^"]*" value="[^"]*"|datetime="[^"]*"|hace [^<"]*|"request_id":"[0-9a-f]*"`)

func TestLeerJuntoNoCambiaLasRespuestas(t *testing.T) {
	t.Run("una empresa", func(t *testing.T) { leerJuntoResponde(t, config.ModeSingle) })
	t.Run("nube", func(t *testing.T) { leerJuntoResponde(t, config.ModeCloud) })
}

func leerJuntoResponde(t *testing.T, modo config.Mode) {
	ctx := context.Background()
	e := newEnv(t, func(c *config.Config) { c.Mode = modo })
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

	paginas := []string{"/", "/?trozo=arriba", "/equipo", "/equipo/jig/", "/equipo/jig/issues", "/equipo/jig/issues/1", "/equipo/jig/cambio/1", "/avisos", "/orgs/equipo/miembros",
		"/orgs/equipo/equipos", "/orgs/equipo/seguridad", "/proyectos", "/buscar?q=Una", "/equipo/nada/", "/equipo/jig/arbol/", "/equipo/jig/arbol/src",
		"/equipo/nada/arbol/", "/nadie/jig/arbol/"}
	api := []string{"/api/v1/projects/equipo/jig", "/api/v1/projects/equipo/jig/issues", "/api/v1/projects/equipo/nada", "/api/v1/projects/nadie/jig/issues",
		"/api/v1/projects", "/api/v1/orgs/equipo/projects"} // solo con token: con cookie no hay API
	visitas := 0
	pide := func(path string, c *http.Cookie, bearer string) (int, string) {
		r := httptest.NewRequest(http.MethodGet, "http://localhost:8080"+path, nil)
		if c != nil {
			r.AddCookie(c)
		}
		if bearer == "" {
			r.Header.Set("Accept", "text/html") // una página entera: con ella se adelanta también la cabecera
		}
		if c == nil && bearer == "" { // cada visita sin cuenta desde su dirección: el freno de las visitas no es lo que se compara
			visitas++
			r.RemoteAddr = fmt.Sprintf("198.18.%d.%d:1234", visitas/250, visitas%250+1)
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
	// Una segunda organización, sin reglas, de la que la dueña es miembro y tiene un proyecto privado: las listas preguntan por las dos.
	exec(`INSERT INTO organizations (slug, name) VALUES ('otra', 'Otra')`)
	exec(`INSERT INTO org_members (org_id, user_id, role) SELECT id, $1, 'owner' FROM organizations WHERE slug = 'otra'`, ana.ID)
	exec(`INSERT INTO projects (org_id, slug, name, jigd_project, visibility) SELECT id, 'aparte', 'aparte', 'aparte', 'private' FROM organizations WHERE slug = 'otra'`)
	compara("dos organizaciones")
	// Una ficha que no vale se rechaza igual aunque el proyecto se lea a la vez.
	for _, p := range api {
		for _, sin := range []bool{true, false} {
			db.SinAdelantar.Store(sin)
			if code, _ := pide(p, nil, "jh_pat_"+strings.Repeat("0", 40)); code != http.StatusUnauthorized {
				t.Errorf("ficha inventada en %s (sin adelantar %v): %d", p, sin, code)
			}
		}
	}

	// Con algo en cada franja de la cabecera: lo leído por adelantado tiene que pintarse igual.
	crecer(t, e, 1, 2)
	exec(`UPDATE users SET created_at = '2026-01-01' WHERE handle IN ('ana', 'leo')`)
	exec(`INSERT INTO org_announcements (org_id, body, starts_at, ends_at) VALUES ($1, 'Aviso de la casa', now() - interval '1 hour', now() + interval '1 day')`, org.ID)
	exec(`INSERT INTO project_announcements (project_id, body, starts_at, ends_at)
		SELECT id, 'Anuncio de jig', now() - interval '1 hour', now() + interval '1 day' FROM projects WHERE slug = 'jig'`)
	exec(`INSERT INTO freeze_windows (project_id, starts_at, ends_at, reason)
		SELECT id, now() - interval '1 hour', now() + interval '1 day', 'Cierre de mes' FROM projects WHERE slug = 'jig'`)
	exec(`INSERT INTO login_alerts (user_id, session_id, device) VALUES ($1, gen_random_uuid(), 'Otro aparato')`, ana.ID)
	exec(`INSERT INTO reports (target_kind, target_id, project_id, reason) SELECT 'project', id::text, id, 'spam' FROM projects WHERE slug = 'jig'`)
	compara("con avisos en la cabecera")
	_, pintada := pide("/equipo/jig/cambio/1", dueña, "")
	for _, franja := range []string{"Aviso de la casa", "Anuncio de jig", "Cierre de mes", "Otro aparato"} {
		if !strings.Contains(pintada, franja) {
			t.Errorf("la página de un cambio no pinta «%s»", franja)
		}
	}
	exec(`INSERT INTO project_blocks (project_id, user_id) SELECT p.id, u.id FROM projects p, users u WHERE p.slug = 'jig' AND u.handle = 'leo'`)
	compara("lector bloqueado")
	exec(`UPDATE projects SET visibility = 'public' WHERE slug = 'jig'`)
	compara("proyecto público")
	exec(`UPDATE projects SET visibility = 'private' WHERE slug = 'jig'`)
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
