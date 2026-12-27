package web_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"jighub/internal/store"
)

// romperQ hace que falle la lectura de una tabla (o vista).
func (e *env) romperQ(t *testing.T, tabla string) {
	t.Helper()
	e.sql(t, "ALTER TABLE "+tabla+" RENAME TO "+tabla+"_fuera")
}

// romperConsultaQ hace fallar solo las consultas cuyo texto lleva marca: la tabla pasa a ser una vista que revienta con ellas.
func (e *env) romperConsultaQ(t *testing.T, tabla, marca string) {
	t.Helper()
	e.romperQ(t, tabla)
	e.sql(t, `CREATE OR REPLACE FUNCTION falla_q(marca text) RETURNS boolean LANGUAGE plpgsql AS $f$
		BEGIN IF position(marca in current_query()) > 0 THEN RAISE EXCEPTION 'fallo de prueba'; END IF; RETURN true; END $f$`)
	e.sql(t, "CREATE VIEW "+tabla+" AS SELECT * FROM "+tabla+"_fuera WHERE falla_q('"+marca+"')")
}

// siEstaQ comprueba lo que la página tiene que decir y lo que no puede dar por cierto.
func siEstaQ(t *testing.T, page string, con, sin []string) {
	t.Helper()
	for _, s := range con {
		if !strings.Contains(page, s) {
			t.Errorf("falta %q", s)
		}
	}
	for _, s := range sin {
		if strings.Contains(page, s) {
			t.Errorf("sobra %q", s)
		}
	}
}

func TestErroresQPaginas(t *testing.T) {
	const (
		parada   = "No se pudo comprobar si el enjambre está parado"
		relacion = "No se pudo comprobar si sigues o bloqueaste esta cuenta"
		seguir   = "No se pudo comprobar si sigues esta organización"
		datos    = "No se pudieron leer los enlaces, el contacto o el dominio"
		lista    = "No se pudieron leer los proyectos de esta organización"
	)
	beto := func(t *testing.T, e *env) { e.addUser(t, "beto", "reader", false) }
	web := func(t *testing.T, e *env) { e.sql(t, `UPDATE organizations SET website = 'https://ejemplo.test'`) }
	casos := []struct {
		nombre, ruta, aviso string
		antes               func(*testing.T, *env)
		romper              func(*testing.T, *env)
		sin                 []string
	}{
		{"parada", "/equipo/jig/enjambre", parada, nil, func(t *testing.T, e *env) { e.romperQ(t, "project_halts") }, nil},
		{"seguir a una persona", "/u/beto", relacion, beto, func(t *testing.T, e *env) { e.romperQ(t, "follows") }, []string{`action="/u/beto/seguir"`}},
		{"bloqueo", "/u/beto", relacion, beto, func(t *testing.T, e *env) { e.romperQ(t, "user_blocks") }, []string{`action="/u/beto/bloquear"`}},
		{"seguir a la organización", "/equipo", seguir, nil, func(t *testing.T, e *env) { e.romperQ(t, "follows") }, []string{`action="/orgs/equipo/seguir"`}},
		{"enlaces", "/equipo", datos, nil, func(t *testing.T, e *env) { e.romperQ(t, "org_links") }, nil},
		{"contacto", "/equipo", datos, nil, func(t *testing.T, e *env) { e.romperQ(t, "org_contacts") }, nil},
		{"dominio", "/equipo", datos, web, func(t *testing.T, e *env) { e.romperQ(t, "org_domains") }, nil},
		{"proyectos", "/equipo", lista, nil, func(t *testing.T, e *env) { e.romperConsultaQ(t, "projects", "name: ListProjects ") },
			[]string{"Todavía no hay proyectos públicos", "no tiene proyectos que puedas ver"}},
		{"tarjetas", "/equipo", lista, nil, func(t *testing.T, e *env) { e.romperConsultaQ(t, "organizations", "p.id = ANY($3)") },
			[]string{"Todavía no hay proyectos públicos", "no tiene proyectos que puedas ver"}},
	}
	for _, c := range casos {
		t.Run(c.nombre, func(t *testing.T) {
			e := newEnv(t)
			e.login(t)
			if c.antes != nil {
				c.antes(t, e)
			}
			siEstaQ(t, expect(t, e.get(t, c.ruta), http.StatusOK), nil, []string{c.aviso})
			c.romper(t, e)
			siEstaQ(t, expect(t, e.get(t, c.ruta), http.StatusOK), []string{c.aviso}, c.sin)
		})
	}
}

// Sin poder contarlos, la lista de issues no se da por vacía.
func TestErroresQIssuesSinCuenta(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	if w := e.cpost(t, "/equipo/jig/issues", url.Values{"titulo": {"Falla el cobro"}, "body": {"texto"}}); w.Code != http.StatusSeeOther {
		t.Fatalf("issue: %d", w.Code)
	}
	e.romperConsultaQ(t, "issues", "name: CountIssues ")
	siEstaQ(t, expect(t, e.get(t, "/equipo/jig/issues"), http.StatusOK), []string{"Falla el cobro"}, []string{"Todavía no hay issues"})
}

func TestErroresQVersiones(t *testing.T) {
	const base = "/equipo/jig/versiones"
	casos := []struct {
		nombre, ruta, aviso, sin string
		romper                   func(*testing.T, *env)
	}{
		{"última en la lista", base, "No se pudo comprobar cuál es la última versión", "",
			func(t *testing.T, e *env) { e.romperConsultaQ(t, "releases", "name: ListLatestCandidates ") }},
		{"última en la versión", base + "/v1", "No se pudo comprobar cuál es la última versión", "",
			func(t *testing.T, e *env) { e.romperConsultaQ(t, "releases", "name: ListLatestCandidates ") }},
		{"adjuntos", base + "/v1", "No pudimos leer los archivos de esta versión", "Esta versión no tiene adjuntos",
			func(t *testing.T, e *env) { e.romperQ(t, "release_attachments") }},
	}
	for _, c := range casos {
		t.Run(c.nombre, func(t *testing.T) {
			e := newEnv(t)
			e.login(t)
			if w := e.postForm(t, base, url.Values{"etiqueta": {"v1"}, "cambio": {"1"}, "accion": {"publicar"}}); w.Code != http.StatusSeeOther {
				t.Fatalf("crear: %d", w.Code)
			}
			siEstaQ(t, expect(t, e.get(t, c.ruta), http.StatusOK), nil, []string{c.aviso})
			c.romper(t, e)
			var sin []string
			if c.sin != "" {
				sin = []string{c.sin}
			}
			siEstaQ(t, expect(t, e.get(t, c.ruta), http.StatusOK), []string{c.aviso}, sin)
		})
	}
}

func TestErroresQIncidente(t *testing.T) {
	const dueno, corridas = "No se pudo leer quién lleva el incidente", "No se pudieron leer las corridas"
	e := newIncidentesEnv(t)
	e.login(t)
	for _, ruta := range []string{"/equipo/jig/verificacion", "/equipo/jig/incidentes/3"} {
		siEstaQ(t, expect(t, e.get(t, ruta), http.StatusOK), []string{"Tomar el incidente"}, []string{dueno, corridas})
	}
	// El jigd de mentira falla las corridas anteriores a la 99.
	siEstaQ(t, expect(t, e.get(t, "/equipo/jig/verificacion?antes=99"), http.StatusOK), []string{corridas}, []string{"Todavía no hay corridas"})
	e.romperQ(t, "incident_owners")
	for _, ruta := range []string{"/equipo/jig/verificacion", "/equipo/jig/incidentes/3"} {
		siEstaQ(t, expect(t, e.get(t, ruta), http.StatusOK), []string{dueno}, []string{"Tomar el incidente", "sin dueño"})
	}
}

// Sin poder leer los proyectos, guardar el resumen no culpa a lo que la persona marcó.
func TestErroresQGuardarResumen(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	var jig string
	if err := e.pl.QueryRow(context.Background(), `SELECT id::text FROM projects WHERE slug = 'jig'`).Scan(&jig); err != nil {
		t.Fatal(err)
	}
	e.romperQ(t, "team_reach")
	w := e.cpost(t, "/ajustes/avisos/resumen", url.Values{"frecuencia": {"nunca"}, "con_proyectos": {"1"}, "proyecto": {jig}})
	e.sql(t, "ALTER TABLE team_reach_fuera RENAME TO team_reach")
	r := httptest.NewRequest(http.MethodGet, origin+"/ajustes/avisos", nil)
	r.AddCookie(e.cookie)
	for _, c := range w.Result().Cookies() {
		r.AddCookie(c)
	}
	page := httptest.NewRecorder()
	e.h.ServeHTTP(page, r)
	siEstaQ(t, expect(t, page, http.StatusOK), []string{`class="flash`}, []string{"Elige hasta"})
}

// Si no se puede leer lo guardado del resumen, no se pinta con «Nunca»: guardarlo lo apagaría.
func TestErroresQResumenSinPreferencias(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	e.sql(t, `INSERT INTO notification_prefs (user_id) SELECT id FROM users WHERE handle = 'ana'`)
	expect(t, e.get(t, "/ajustes/avisos"), http.StatusOK)
	// La primera lectura va bien y la segunda, la del resumen, falla.
	e.romperQ(t, "notification_prefs")
	e.sql(t, `CREATE SEQUENCE veces_q`)
	e.sql(t, `CREATE FUNCTION a_la_segunda_q() RETURNS boolean LANGUAGE plpgsql AS $f$
		BEGIN IF position('name: GetPrefs ' in current_query()) > 0 AND nextval('veces_q') > 1 THEN RAISE EXCEPTION 'fallo de prueba'; END IF; RETURN true; END $f$`)
	e.sql(t, `CREATE VIEW notification_prefs AS SELECT * FROM notification_prefs_fuera WHERE a_la_segunda_q()`)
	expect(t, e.get(t, "/ajustes/avisos"), http.StatusInternalServerError, "No pudimos leer tus ajustes")
}

// Un aviso cuyo permiso no se puede comprobar sigue sin enseñarse, pero ni la web ni la API dicen que no lo hay.
func TestErroresQAvisoSinComprobar(t *testing.T) {
	const aviso, titulo = "Faltan avisos", "Se revirtió el cobro"
	e := newEnv(t)
	e.login(t)
	beto := e.addUser(t, "beto", "", false)
	e.lectorDeJig(t, beto.ID)
	e.sessionFor(t, beto.ID)
	ctx := context.Background()
	p, err := e.q.GetProject(ctx, store.GetProjectParams{OrgID: mustOrg(t, e).ID, Slug: "jig"})
	if err != nil {
		t.Fatal(err)
	}
	var id string
	at := time.Now().Add(-time.Hour)
	if err := e.pl.QueryRow(ctx, `INSERT INTO notifications (user_id, project_id, kind, urgency, subject, title, created_at, updated_at)
		VALUES ($1, $2, 'reversion', 'inmediata', '@2', $3, $4, $4) RETURNING id::text`, beto.ID, p.ID, titulo, at).Scan(&id); err != nil {
		t.Fatal(err)
	}
	token := e.newToken(t, "avisos", "user.read", "user.notifications")
	siEstaQ(t, expect(t, e.get(t, "/avisos"), http.StatusOK), []string{titulo}, []string{aviso})
	expect(t, e.bearer(t, http.MethodGet, "/api/v1/user/events", token, ""), http.StatusOK, titulo)

	e.romperConsultaQ(t, "project_roles_live", "name: RolesOfUserOnProject ")

	siEstaQ(t, expect(t, e.get(t, "/avisos"), http.StatusOK), []string{aviso}, []string{titulo, "No hay avisos"})
	for _, c := range []struct{ metodo, ruta, envio string }{
		{http.MethodGet, "/api/v1/user/notifications", ""},
		{http.MethodGet, "/api/v1/user/events", ""},
		{http.MethodPut, "/api/v1/user/notifications/" + id, `{"state":"hecha"}`},
		{http.MethodPost, "/api/v1/user/notifications/done-all", `{}`},
	} {
		w := e.bearer(t, c.metodo, c.ruta, token, c.envio)
		if w.Code != http.StatusInternalServerError || !strings.Contains(body(w), "server_error") {
			t.Errorf("%s %s: %d %s", c.metodo, c.ruta, w.Code, body(w))
		}
	}
}
