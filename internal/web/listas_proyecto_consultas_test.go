package web_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Quién destacó y quién observa un proyecto, sus derivados y las listas de seguidores y seguidos: los viajes a la base (lo que
// va en un lote es uno) no crecen con las filas, con sesión y sin ella.
func TestListasDeProyectoSinViajesPorFila(t *testing.T) {
	e, contador := countingEnv(t)
	e.login(t)
	publicJig(t, e)
	// Cada paso suma, por fila: una organización pública, un derivado público de jig en ella, una persona y un agente de esa
	// organización que destacan y observan jig y siguen a ana, y ana los sigue a ellos y a la organización.
	crecer := func(desde, hasta int) {
		for _, q := range []string{
			`INSERT INTO organizations (slug, name, private) SELECT 'org-' || n, 'Org ' || n, false FROM generate_series($1::int, $2::int) n`,
			`INSERT INTO projects (org_id, slug, name, jigd_project, visibility, origin_project_id, origin_tx)
				SELECT o.id, 'der-' || n, 'der-' || n, 'der-' || n, 'public', j.id, 1
				FROM generate_series($1::int, $2::int) n JOIN organizations o ON o.slug = 'org-' || n JOIN projects j ON j.slug = 'jig'`,
			`INSERT INTO users (handle, display_name) SELECT 'per-' || n, 'Persona ' || n FROM generate_series($1::int, $2::int) n`,
			`INSERT INTO users (handle, display_name, kind, responsible_org_id, agent_public)
				SELECT 'bot-' || n, 'Bot ' || n, 'agent', o.id, true FROM generate_series($1::int, $2::int) n JOIN organizations o ON o.slug = 'org-' || n`,
			`INSERT INTO stars (user_id, project_id) SELECT u.id, j.id FROM generate_series($1::int, $2::int) n
				JOIN users u ON u.handle IN ('per-' || n, 'bot-' || n) JOIN projects j ON j.slug = 'jig'`,
			`INSERT INTO project_subscriptions (user_id, project_id, level, explicit) SELECT u.id, j.id, 'todo', true
				FROM generate_series($1::int, $2::int) n JOIN users u ON u.handle IN ('per-' || n, 'bot-' || n) JOIN projects j ON j.slug = 'jig'`,
			`INSERT INTO follows (follower_id, followee_user_id) SELECT u.id, a.id FROM generate_series($1::int, $2::int) n
				JOIN users u ON u.handle IN ('per-' || n, 'bot-' || n) JOIN users a ON a.handle = 'ana'`,
			`INSERT INTO follows (follower_id, followee_user_id) SELECT a.id, u.id FROM generate_series($1::int, $2::int) n
				JOIN users u ON u.handle IN ('per-' || n, 'bot-' || n) JOIN users a ON a.handle = 'ana'`,
			`INSERT INTO follows (follower_id, followee_org_id) SELECT a.id, o.id FROM generate_series($1::int, $2::int) n
				JOIN organizations o ON o.slug = 'org-' || n JOIN users a ON a.handle = 'ana'`,
		} {
			e.sql(t, q, desde, hasta)
		}
	}
	// Lo de una organización privada: su agente no se lista y, sin cuenta, ni ella ni su derivado privado salen.
	for _, q := range []string{
		`INSERT INTO organizations (slug, name, private) VALUES ('oculta', 'Org Oculta', true)`,
		`INSERT INTO projects (org_id, slug, name, jigd_project, visibility, origin_project_id, origin_tx)
			SELECT o.id, 'der-oculto', 'der-oculto', 'der-oculto', 'private', j.id, 1 FROM organizations o, projects j WHERE o.slug = 'oculta' AND j.slug = 'jig'`,
		`INSERT INTO users (handle, display_name, kind, responsible_org_id, agent_public)
			SELECT 'bot-oculto', 'Bot oculto', 'agent', id, true FROM organizations WHERE slug = 'oculta'`,
		`INSERT INTO stars (user_id, project_id) SELECT u.id, j.id FROM users u, projects j WHERE u.handle = 'bot-oculto' AND j.slug = 'jig'`,
		`INSERT INTO project_subscriptions (user_id, project_id, level, explicit) SELECT u.id, j.id, 'todo', true
			FROM users u, projects j WHERE u.handle = 'bot-oculto' AND j.slug = 'jig'`,
		`INSERT INTO follows (follower_id, followee_user_id) SELECT u.id, a.id FROM users u, users a WHERE u.handle = 'bot-oculto' AND a.handle = 'ana'`,
		`INSERT INTO follows (follower_id, followee_org_id) SELECT a.id, o.id FROM users a, organizations o WHERE a.handle = 'ana' AND o.slug = 'oculta'`,
	} {
		e.sql(t, q)
	}
	cookie := e.cookie
	paginas := []string{"/equipo/jig/comunidad", "/equipo/jig/derivados", "/u/ana?pestana=seguidores", "/u/ana?pestana=siguiendo"}
	medir := func(paso string) map[string]int {
		out := map[string]int{}
		for _, sesion := range []string{"con sesión", "sin cuenta"} {
			if e.cookie = cookie; sesion == "sin cuenta" {
				e.cookie = nil
			}
			for _, path := range paginas {
				visitar := func() (int, string) {
					r := httptest.NewRequest(http.MethodGet, "http://localhost:8080"+path, nil)
					r.Header.Set("Accept", "text/html")
					if e.cookie != nil {
						r.AddCookie(e.cookie)
					}
					w := httptest.NewRecorder()
					e.h.ServeHTTP(w, r)
					return w.Code, w.Body.String()
				}
				visitar()
				var codigo int
				var pagina string
				contador.during(func() { codigo, pagina = visitar() })
				que := sesion + " " + path
				out[que] = len(contador.viajes)
				t.Logf("%s %s: %d en %d idas", paso, que, codigo, len(contador.viajes))
				t.Log("\n" + strings.Join(contador.viajes, "\n"))
				if codigo != http.StatusOK {
					t.Fatalf("%s %s: %d", paso, que, codigo)
				}
				for _, s := range []string{"bot-oculto", "der-oculto", "Org Oculta"} {
					// Quien es de la instalación ve la organización y el derivado; el agente de una privada no lo lista nadie.
					if strings.Contains(pagina, s) && (e.cookie == nil || s == "bot-oculto") {
						t.Errorf("%s: sale %q", que, s)
					}
				}
				if paso == "muchas" {
					want := []string{"bot-12", "per-12"}
					switch path {
					case "/equipo/jig/derivados":
						want = []string{"der-12"}
					case "/u/ana?pestana=siguiendo":
						want = append(want, "Org 12")
					}
					for _, s := range want {
						if !strings.Contains(pagina, s) {
							t.Errorf("%s: falta %q", que, s)
						}
					}
				}
			}
		}
		e.cookie = cookie
		return out
	}
	crecer(1, 2)
	pocas := medir("pocas")
	crecer(3, 12)
	muchas := medir("muchas")
	for que, n := range muchas {
		t.Logf("%-50s %d -> %d viajes", que, pocas[que], n)
		if n > pocas[que] {
			t.Errorf("%s: %d viajes con 2 filas y %d con 12", que, pocas[que], n)
		}
	}
}
