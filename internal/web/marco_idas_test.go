package web_test

// Lo que la cabecera y el proyecto preguntan de una página con sesión viaja junto y una sola vez.

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/config"
	"jighub/internal/db"
	"jighub/internal/web"
)

// idasDe es un entorno con sesión y la función que pide una página (con ficha, la API) y devuelve, de la segunda visita, lo que
// fue en cada viaje a la base.
func idasDe(t *testing.T) (*env, func(path, ficha string) []string) {
	t.Helper()
	ctx := context.Background()
	e := newEnv(t)
	e.login(t)
	if w := e.cpost(t, "/equipo/jig/issues", url.Values{"titulo": {"Una"}, "texto": {"cuerpo"}}); w.Code != http.StatusSeeOther {
		t.Fatalf("crear issue: %d", w.Code)
	}
	count := &contador{}
	tracer := db.Tracer()
	count.QueryTracer, count.AcquireTracer = tracer, tracer.(pgxpool.AcquireTracer)
	pc := e.pool(t).Config()
	pc.ConnConfig.Tracer = count
	pool, err := pgxpool.NewWithConfig(ctx, pc)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	cfg := config.Config{Mode: config.ModeSingle, BaseURL: "http://localhost:8080", OrgSlug: "equipo", OrgName: "Equipo", OrgPublic: true, SyncAll: true, DataDir: t.TempDir()}
	srv, err := web.New(ctx, cfg, pool, fakeJigd(t, t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	srv.Bootstrap(ctx)
	e.h = srv.Handler()
	return e, func(path, ficha string) []string {
		t.Helper()
		var code int
		visit := func() {
			r := httptest.NewRequest(http.MethodGet, "http://localhost:8080"+path, nil)
			if ficha == "" {
				r.AddCookie(e.cookie)
				r.Header.Set("Accept", "text/html")
			} else {
				r.Header.Set("Authorization", "Bearer "+ficha)
			}
			w := httptest.NewRecorder()
			e.h.ServeHTTP(w, r)
			code = w.Code
		}
		visit()
		total, _, _ := count.medir(visit)
		if code != http.StatusOK {
			t.Fatalf("%s: %d", path, code)
		}
		t.Logf("MARCO %s: %d consultas en %d idas", path, total, len(count.idas))
		for i, ida := range count.idas {
			t.Logf("MARCO   %2d  %s", i+1, ida)
		}
		return count.idas
	}
}

// donde son los viajes en que salió una consulta, una vez por cada vez que salió.
func donde(idas []string, que string) (out []int) {
	for i, ida := range idas {
		for _, q := range strings.Split(ida, " + ") {
			if strings.HasPrefix(q, que) {
				out = append(out, i+1)
			}
		}
	}
	return out
}

func TestElMarcoDeUnaPaginaVaJunto(t *testing.T) {
	e, medir := idasDe(t)
	crecer(t, e, 1, 1)
	e.sql(t, `UPDATE users SET created_at = '2026-01-01'`) // así le faltan las novedades y se pregunta si las leyó

	cambio := medir("/equipo/jig/cambio/1", "")
	for _, q := range []string{"GetSessionUser", "ListPendingLoginAlerts", "ReportSeen", "GetOrgAnnouncementForMember", "PendingForBadge",
		"IsBlockedInProject", "CountOpenModerationOfProject", "SELECT id, body, starts_at, ends_at FROM project_announcements",
		"CountIssues", "CountProposals", "SELECT w.id, w.trunk"} {
		if en := donde(cambio, q); len(en) != 1 || en[0] > 3 {
			t.Errorf("%s: tenía que salir una vez, en los tres primeros viajes; salió en %v", q, en)
		}
	}
	avisos := medir("/avisos", "")
	alertas, novedades := donde(avisos, "ListPendingLoginAlerts"), donde(avisos, "ReportSeen")
	if len(alertas) != 1 || len(novedades) != 1 || alertas[0] != novedades[0] {
		t.Errorf("los accesos nuevos (%v) y las novedades (%v) tenían que ir una vez y juntos", alertas, novedades)
	}
	// La página de una organización junta sus lecturas y las de la cabecera (perfiles.go).
	if org := medir("/equipo", ""); len(org) > 11 {
		t.Errorf("/equipo: %d viajes a la base, y su tope es 11", len(org))
	}
}

// Lo que cada organización impone (redes, dos pasos, SSO y duración de la sesión) se lee en una sola ida: también en las listas
// que preguntan por varias y en las páginas de una organización con las políticas puestas.
func TestLasComprobacionesVanEnUnaIda(t *testing.T) {
	e, medir := idasDe(t)
	ficha := tokenRe.FindString(expect(t, e.cpost(t, "/ajustes/tokens", url.Values{"nombre": {"CLI"}, "dias": {"30"},
		"permiso": {"project.read", "org.read"}, "alcance": {"todos"}}), 200, "Token «CLI»"))
	for _, slug := range []string{"otra", "tercera"} {
		e.sql(t, `INSERT INTO organizations (slug, name) VALUES ($1, $1)`, slug)
		e.sql(t, `INSERT INTO org_members (org_id, user_id, role) SELECT o.id, u.id, 'owner' FROM organizations o, users u WHERE o.slug = $1 AND u.handle = 'ana'`, slug)
		e.sql(t, `INSERT INTO projects (org_id, slug, name, jigd_project, visibility) SELECT o.id, 'p', 'p', 'p-' || o.slug, 'private' FROM organizations o WHERE o.slug = $1`, slug)
	}
	// juntas mira que cada lectura de ques salga en un solo viaje, y el mismo para todas.
	juntas := func(path, ficha string, veces int, ques ...string) {
		t.Helper()
		idas := medir(path, ficha)
		var primera int
		for _, que := range ques {
			en := donde(idas, que)
			if len(en) == 0 {
				t.Errorf("%s: %s no salió", path, que)
				continue
			}
			if primera == 0 {
				primera = en[0]
			}
			if en[0] != primera || en[len(en)-1] != primera || len(en) != veces {
				t.Errorf("%s: %s tenía que salir %d veces, todas en el viaje %d; salió en %v", path, que, veces, primera, en)
			}
		}
	}
	for _, path := range []string{"/buscar?q=Una", "/proyectos"} {
		juntas(path, "", 3, "GetOrgNetworksFor", "StrongAuthBlocked", "SSOBlocked", "SessionTooOld")
	}
	juntas("/api/v1/projects", ficha, 3, "GetOrgNetworksFor", "StrongAuthBlocked") // con ficha no se mira la sesión

	ana, org := mustUser(t, e, "ana"), mustOrg(t, e)
	e.sql(t, `UPDATE organizations SET require_sso = true, session_max_hours = 720 WHERE slug = 'equipo'`)
	verificarSSO(t, e, ana.ID, org.ID, nil)
	for _, path := range []string{"/orgs/equipo/miembros", "/orgs/equipo/equipos"} {
		juntas(path, "", 1, "SSOBlocked", "SessionTooOld", "StrongAuthBlocked", "GetOrgNetworksFor")
	}
}
