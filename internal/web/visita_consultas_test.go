package web_test

import (
	"context"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"jighub/internal/store"
)

// El perfil de una persona o de un agente, visto sin cuenta: los viajes a la base (lo que va en un lote es uno) tienen tope y
// no crecen con sus proyectos, organizaciones, ayudas reconocidas ni listas.
func TestVisitaSinCuentaPideLoJusto(t *testing.T) {
	e, contador := countingEnv(t)
	e.login(t)
	ctx := context.Background()
	publicJig(t, e)
	ana := mustUser(t, e, "ana")
	if _, err := e.q.CreateAgent(ctx, store.CreateAgentParams{Handle: "robot", DisplayName: "Robot", ResponsibleUserID: &ana.ID}); err != nil {
		t.Fatal(err)
	}
	e.sql(t, `UPDATE users SET agent_public = true WHERE handle = 'robot'`)
	crecer := crecerPerfil(t, e)
	crecer(1, 1)
	e.cookie = nil

	visitar := func(path, lang string) (int, string) {
		r := httptest.NewRequest(http.MethodGet, "http://localhost:8080"+path, nil)
		r.Header.Set("Accept", "text/html")
		r.Header.Set("Accept-Language", lang)
		w := httptest.NewRecorder()
		e.h.ServeHTTP(w, r)
		return w.Code, w.Body.String()
	}
	paginas := []string{"/u/ana", "/u/ana?pestana=proyectos", "/u/ana?pestana=destacados", "/u/ana?pestana=seguidores", "/u/robot"}
	topeIdas := map[string]int{"/u/ana": 14, "/u/ana?pestana=proyectos": 11, "/u/ana?pestana=destacados": 12, "/u/ana?pestana=seguidores": 12, "/u/robot": 9}
	medir := func(paso string) {
		for _, path := range paginas {
			visitar(path, "en")
			var codigo int
			by := contador.during(func() { codigo, _ = visitar(path, "en") })
			viajes := len(contador.viajes)
			var detalle []string
			for _, n := range slices.Sorted(maps.Keys(by)) {
				detalle = append(detalle, fmt.Sprintf("%2d %s", by[n], n))
			}
			t.Logf("%s %s: %d, %d consultas en %d idas\n%s\nviajes:\n%s", paso, path, codigo, total(by), viajes,
				strings.Join(detalle, "\n"), strings.Join(contador.viajes, "\n"))
			if codigo != http.StatusOK || viajes > topeIdas[path] {
				t.Errorf("%s %s: %d en %d idas, y su tope es %d\n%s", paso, path, codigo, viajes, topeIdas[path], strings.Join(contador.viajes, "\n"))
			}
		}
	}
	medir("pocas")
	crecer(2, 12)
	medir("muchas")
	for _, path := range paginas {
		for _, lang := range []string{"en", "es"} {
			codigo, pagina := visitar(path, lang)
			volcar(t, lang+strings.NewReplacer("/", "_", "?", "_", "=", "_").Replace(path), codigo, pagina)
		}
	}
}

// crecerPerfil suma, del número desde al hasta, proyectos públicos en organizaciones distintas, con cambios de ana,
// destacados por ella; ana es miembro de esas organizaciones y las enseña en su perfil, y en cada proyecto le reconocen una
// ayuda.
func crecerPerfil(t *testing.T, e *env) func(desde, hasta int) {
	return func(desde, hasta int) {
		t.Helper()
		for _, q := range []string{
			`INSERT INTO organizations (slug, name) SELECT 'org-' || n, 'Org ' || n FROM generate_series($1::int, $2::int) n`,
			`INSERT INTO projects (org_id, slug, name, jigd_project, visibility) SELECT o.id, 'p-' || n, 'p-' || n, 'p-' || n, 'public'
				FROM generate_series($1::int, $2::int) n JOIN organizations o ON o.slug = 'org-' || n`,
			`INSERT INTO trunk_index (project_id, tx, parent, kind, agent, human, motive, task, folder, files, has_notes, landed_at)
				SELECT p.id, 1, 0, 'land', 'ana', 'ana', 'motivo', 'tarea', 'f', 1, false, now() - interval '1 hour'
				FROM generate_series($1::int, $2::int) n JOIN projects p ON p.slug = 'p-' || n`,
			`INSERT INTO change_authorship (project_id, trunk, tx, author_id, merger_id, source) SELECT p.id, '', 1, u.id, u.id, 'jighub'
				FROM users u, generate_series($1::int, $2::int) n JOIN projects p ON p.slug = 'p-' || n WHERE u.handle = 'ana'`,
			`INSERT INTO org_members (org_id, user_id, role, on_profile) SELECT o.id, u.id, 'reader', true
				FROM users u, generate_series($1::int, $2::int) n JOIN organizations o ON o.slug = 'org-' || n WHERE u.handle = 'ana'`,
			`INSERT INTO help_credits (project_id, user_id, kind) SELECT p.id, u.id, 'revisar'
				FROM users u, generate_series($1::int, $2::int) n JOIN projects p ON p.slug = 'p-' || n WHERE u.handle = 'ana'`,
			`INSERT INTO project_lists (user_id, slug, name) SELECT u.id, 'lista-' || n, 'Lista ' || n
				FROM users u, generate_series($1::int, $2::int) n WHERE u.handle = 'ana' AND n <= 10`,
			`INSERT INTO stars (user_id, project_id) SELECT u.id, p.id FROM users u, generate_series($1::int, $2::int) n
				JOIN projects p ON p.slug = 'p-' || n WHERE u.handle = 'ana'`,
		} {
			e.sql(t, q, desde, hasta)
		}
	}
}

// El perfil visto con sesión (el propio con todas sus pestañas, el de otra persona y el de un agente del que se responde): los
// viajes a la base tienen tope y no crecen con sus proyectos, organizaciones, listas, seguidos, seguidores, agentes ni temas.
func TestPerfilConSesionPideLoJusto(t *testing.T) {
	e, contador := countingEnv(t)
	e.login(t)
	ctx := context.Background()
	publicJig(t, e)
	ana := mustUser(t, e, "ana")
	if _, err := e.q.CreateAgent(ctx, store.CreateAgentParams{Handle: "robot", DisplayName: "Robot", ResponsibleUserID: &ana.ID}); err != nil {
		t.Fatal(err)
	}
	e.sql(t, `UPDATE users SET agent_public = true WHERE handle = 'robot'`)
	e.sql(t, `INSERT INTO users (handle, display_name) VALUES ('bea', 'Bea')`)
	proyectos := crecerPerfil(t, e)
	// Además, con sesión: gente y organizaciones seguidas y seguidoras, agentes propios, temas, y lo mismo en el perfil de bea.
	crecer := func(desde, hasta int) {
		t.Helper()
		proyectos(desde, hasta)
		for _, q := range []string{
			`INSERT INTO users (handle, display_name) SELECT 'gente-' || n, 'Gente ' || n FROM generate_series($1::int, $2::int) n`,
			`INSERT INTO users (handle, display_name, kind, responsible_user_id, agent_public) SELECT 'bot-' || n, 'Bot ' || n, 'agent', u.id, true
				FROM users u, generate_series($1::int, $2::int) n WHERE u.handle = 'ana'`,
			`INSERT INTO follows (follower_id, followee_user_id) SELECT u.id, g.id FROM users u, generate_series($1::int, $2::int) n
				JOIN users g ON g.handle = 'gente-' || n WHERE u.handle IN ('ana', 'bea')`,
			`INSERT INTO follows (follower_id, followee_user_id) SELECT g.id, u.id FROM users u, generate_series($1::int, $2::int) n
				JOIN users g ON g.handle = 'gente-' || n WHERE u.handle IN ('ana', 'bea')`,
			`INSERT INTO follows (follower_id, followee_org_id) SELECT u.id, o.id FROM users u, generate_series($1::int, $2::int) n
				JOIN organizations o ON o.slug = 'org-' || n WHERE u.handle IN ('ana', 'bea')`,
			`INSERT INTO users (handle, display_name, kind, responsible_user_id, agent_public) SELECT 'ajeno-' || n, 'Ajeno ' || n, 'agent', g.id, true
				FROM generate_series($1::int, $2::int) n JOIN users g ON g.handle = 'gente-' || n`,
			`INSERT INTO follows (follower_id, followee_user_id) SELECT u.id, g.id FROM users u, generate_series($1::int, $2::int) n
				JOIN users g ON g.handle = 'ajeno-' || n WHERE u.handle IN ('ana', 'bea')`,
			`INSERT INTO follows (follower_id, followee_user_id) SELECT g.id, u.id FROM users u, generate_series($1::int, $2::int) n
				JOIN users g ON g.handle = 'ajeno-' || n WHERE u.handle IN ('ana', 'bea')`,
			`INSERT INTO topic_follows (user_id, topic) SELECT u.id, 'tema-' || n FROM users u, generate_series($1::int, $2::int) n WHERE u.handle = 'ana'`,
			`INSERT INTO org_members (org_id, user_id, role, on_profile) SELECT o.id, u.id, 'reader', true
				FROM users u, generate_series($1::int, $2::int) n JOIN organizations o ON o.slug = 'org-' || n WHERE u.handle = 'bea'`,
			`INSERT INTO help_credits (project_id, user_id, kind) SELECT p.id, u.id, 'revisar'
				FROM users u, generate_series($1::int, $2::int) n JOIN projects p ON p.slug = 'p-' || n WHERE u.handle = 'bea'`,
			`INSERT INTO stars (user_id, project_id) SELECT u.id, p.id FROM users u, generate_series($1::int, $2::int) n
				JOIN projects p ON p.slug = 'p-' || n WHERE u.handle = 'bea'`,
			`INSERT INTO change_authorship (project_id, trunk, tx, author_id, merger_id, source) SELECT p.id, 'rama', 2, u.id, u.id, 'jighub'
				FROM users u, generate_series($1::int, $2::int) n JOIN projects p ON p.slug = 'p-' || n WHERE u.handle = 'bea'`,
		} {
			e.sql(t, q, desde, hasta)
		}
	}
	crecer(1, 1)

	paginas := []string{"/u/ana", "/u/ana?pestana=proyectos", "/u/ana?pestana=destacados", "/u/ana?pestana=seguidores",
		"/u/ana?pestana=siguiendo", "/u/bea", "/u/bea?pestana=destacados", "/u/bea?pestana=siguiendo", "/u/robot"}
	// Como un navegador: así la cabecera se lee con lo demás.
	abrir := func(path, lang string) (int, string) {
		r := httptest.NewRequest(http.MethodGet, "http://localhost:8080"+path, nil)
		r.AddCookie(e.cookie)
		r.Header.Set("Accept", "text/html")
		r.Header.Set("Accept-Language", lang)
		w := httptest.NewRecorder()
		e.h.ServeHTTP(w, r)
		return w.Code, w.Body.String()
	}
	topeIdas := map[string]int{"/u/ana": 14, "/u/ana?pestana=proyectos": 12, "/u/ana?pestana=destacados": 13,
		"/u/ana?pestana=seguidores": 14, "/u/ana?pestana=siguiendo": 15, "/u/bea": 14, "/u/bea?pestana=destacados": 14,
		"/u/bea?pestana=siguiendo": 15, "/u/robot": 9}
	medir := func(paso string) {
		for _, path := range paginas {
			abrir(path, "en")
			var codigo int
			by := contador.during(func() { codigo, _ = abrir(path, "en") })
			viajes := len(contador.viajes)
			var detalle []string
			for _, n := range slices.Sorted(maps.Keys(by)) {
				detalle = append(detalle, fmt.Sprintf("%2d %s", by[n], n))
			}
			t.Logf("%s %s: %d, %d consultas en %d idas\n%s\nviajes:\n%s", paso, path, codigo, total(by), viajes,
				strings.Join(detalle, "\n"), strings.Join(contador.viajes, "\n"))
			if codigo != http.StatusOK || viajes > topeIdas[path] {
				t.Errorf("%s %s: %d en %d idas, y su tope es %d\n%s", paso, path, codigo, viajes, topeIdas[path], strings.Join(contador.viajes, "\n"))
			}
		}
	}
	medir("pocas")
	crecer(2, 12)
	medir("muchas")
	for _, path := range paginas {
		for _, lang := range []string{"en", "es"} {
			codigo, pagina := abrir(path, lang)
			volcar(t, "sesion_"+lang+strings.NewReplacer("/", "_", "?", "_", "=", "_").Replace(path), codigo, pagina)
		}
	}
}
