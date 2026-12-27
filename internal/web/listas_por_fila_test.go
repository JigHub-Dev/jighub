package web_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"jighub/internal/auth"
	"jighub/internal/codesearch/fakejigd"
	"jighub/internal/config"
	"jighub/internal/dbtest"
	"jighub/internal/idioma"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web"
)

// Buscar propuestas, listar discusiones y mis suscripciones preguntan a la base lo mismo con 2 filas que con 9, y los
// recados de un agente, de varios proyectos, no leen sus proyectos uno por uno.
func TestLasListasNoPreguntanPorFila(t *testing.T) {
	ctx := t.Context()
	e := newEnv(t)
	e.login(t)
	token := tokenRe.FindString(expect(t, e.cpost(t, "/ajustes/tokens", url.Values{"nombre": {"CLI"}, "dias": {"30"},
		"permiso": {"project.read", "project.comment", "user.read", "org.read"}, "alcance": {"todos"}}), 200, "Token «CLI»"))
	pool, seen := dbtest.Contado(t, e.pool(t))
	srv, err := web.New(ctx, config.Config{Mode: config.ModeSingle, BaseURL: "http://localhost:8080", OrgSlug: "equipo", OrgName: "Equipo",
		OrgPublic: true, SyncAll: true, DataDir: t.TempDir()}, pool, fakeJigd(t, t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	srv.Bootstrap(ctx)
	h := srv.Handler()
	call := func(method, path, body string) string {
		t.Helper()
		r := httptest.NewRequest(method, "http://localhost:8080"+path, strings.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+token)
		r.Header.Set("Jighub-Agent", "sonda")
		if body != "" {
			r.Header.Set("Content-Type", "application/json")
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code >= 300 {
			t.Fatalf("%s %s: %d %s", method, path, w.Code, w.Body.String())
		}
		return w.Body.String()
	}
	e.sql(t, `UPDATE projects SET discussions_on = true`)
	call(http.MethodPost, "/api/v1/projects/equipo/jig/discussions", `{"title":"La primera","body":"Una pregunta","category":"ideas"}`)
	e.sql(t, `INSERT INTO users (handle, display_name, kind, responsible_user_id) SELECT 'bot-uno', 'Bot', 'agent', id FROM users WHERE handle = 'ana'`)

	// crecer añade, del número desde al hasta: un autor y su discusión, una propuesta, un issue, el seguir las tres y un
	// proyecto con un recado.
	crecer := func(desde, hasta int) {
		for _, q := range []string{
			`INSERT INTO users (handle, display_name) SELECT 'autor-' || n, 'Autor ' || n FROM generate_series($1::int, $2::int) n`,
			`INSERT INTO discussions (project_id, number, category_id, title, author_id, author_name)
				SELECT d.project_id, 100 + n, d.category_id, 'Una charla ' || n || '.', u.id, u.handle FROM generate_series($1::int, $2::int) n
				JOIN users u ON u.handle = 'autor-' || n JOIN discussions d ON d.number = 1`,
			`INSERT INTO proposals (project_id, number, title, base_tx, author_kind, author_name)
				SELECT p.id, 200 + n, 'Una propuesta ' || n || '.', 1, 'user', 'ana' FROM projects p, generate_series($1::int, $2::int) n WHERE p.slug = 'jig'`,
			`INSERT INTO proposal_revisions (proposal_id, rev, base_tx, by_name, files) SELECT id, 1, 1, 'ana', number FROM proposals
				WHERE number BETWEEN 200 + $1::int AND 200 + $2::int`,
			`INSERT INTO issues (project_id, number, title, author_kind, author_name)
				SELECT p.id, 300 + n, 'Un asunto ' || n || '.', 'user', 'ana' FROM projects p, generate_series($1::int, $2::int) n WHERE p.slug = 'jig'`,
			`INSERT INTO conv_subscriptions (project_id, subject_kind, subject_key, user_id, state, reason)
				SELECT p.id, k.kind, (k.base + n)::text, u.id, 'subscribed', 'manual' FROM projects p, users u, generate_series($1::int, $2::int) n,
				(VALUES ('discussion', 100), ('proposal', 200), ('issue', 300)) k(kind, base) WHERE p.slug = 'jig' AND u.handle = 'ana'`,
			`INSERT INTO projects (org_id, slug, name, jigd_project, visibility) SELECT o.id, 'rec-' || n, 'rec-' || n, 'rec-' || n, 'private'
				FROM organizations o, generate_series($1::int, $2::int) n WHERE o.slug = 'equipo'`,
			`INSERT INTO agent_errands (project_id, account, agent, body, author, author_name, relation, expires_at)
				SELECT p.id, u.id, 'sonda', 'Recado ' || n, u.id, 'ana', 'responsable', now() + interval '1 day'
				FROM users u, generate_series($1::int, $2::int) n JOIN projects p ON p.slug = 'rec-' || n WHERE u.handle = 'ana'`,
		} {
			e.sql(t, q, desde, hasta)
		}
	}
	paths := []string{
		"/api/v1/search/issues?q=is%3Apropuesta+Una",
		"/api/v1/projects/equipo/jig/discussions",
		"/api/v1/user/subscriptions",
		"/api/v1/user/errands",
	}
	medir := func(path string) ([]string, string) {
		call(http.MethodGet, path, "") // la primera escribe lo que solo pasa una vez
		seen.Tomar("")
		body := call(http.MethodGet, path, "")
		return seen.Tomar(""), body
	}
	crecer(1, 2)
	// Uno de cada antes de medir: lo oculto y lo de un agente se piden igual con pocas filas.
	e.sql(t, `UPDATE discussions SET hidden = true WHERE number = 102`)
	e.sql(t, `UPDATE discussions SET author_id = u.id, author_name = u.handle FROM users u WHERE u.handle = 'bot-uno' AND number = 101`)
	pocas := map[string]int{}
	for _, path := range paths[:3] {
		asked, _ := medir(path)
		pocas[path] = len(asked)
	}
	crecer(3, 9)
	bodies := map[string]string{}
	for _, path := range paths[:3] {
		var asked []string
		asked, bodies[path] = medir(path)
		t.Logf("%s: %d consultas con 2 filas, %d con 9", path, pocas[path], len(asked))
		if len(asked) > pocas[path] {
			t.Errorf("%s: %d consultas con 2 filas y %d con 9: algo se lee fila por fila", path, pocas[path], len(asked))
		}
	}
	// Los permisos de cada proyecto se siguen preguntando uno a uno; lo que no, es leer el proyecto.
	var asked []string
	asked, bodies[paths[3]] = medir(paths[3])
	one := 0
	for _, q := range asked {
		if strings.Contains(q, "name: GetProjectByID ") {
			one++
		}
	}
	t.Logf("%s: %d consultas, %d de un proyecto suelto", paths[3], len(asked), one)
	if one > 0 {
		t.Errorf("%s: %d veces lee un proyecto suelto: van todos de una vez", paths[3], one)
	}

	// Lo que se contesta sigue siendo lo mismo.
	for path, want := range map[string][]string{
		paths[0]: {`"Una propuesta 9."`, `"files":209`},
		paths[1]: {`"Una charla 9."`, `"handle":"autor-9","kind":"person"`, `"handle":"bot-uno","kind":"agent"`},
		paths[2]: {`"Una charla 9."`, `"Una propuesta 9."`, `"Un asunto 9."`, `/equipo/jig/discusiones/109"`},
		paths[3]: {`"Recado 9"`, `"project":"equipo/rec-9"`},
	} {
		for _, w := range want {
			if !strings.Contains(bodies[path], w) {
				t.Errorf("%s: falta %s en %s", path, w, bodies[path])
			}
		}
	}
	if strings.Contains(bodies[paths[2]], "Una charla 2.") {
		t.Errorf("seguir una discusión oculta no enseña su título: %s", bodies[paths[2]])
	}
}

// Las listas que juntan varios proyectos (issues, propuestas, las listas de proyectos de la API) preguntan a la base lo mismo
// con 2 proyectos que con 9, y «Esperan respuesta» de una organización no lee las colas de un proyecto donde no hay nada.
func TestLasListasDeVariosProyectosNoPreguntanPorProyecto(t *testing.T) {
	ctx := t.Context()
	e := newEnv(t)
	e.login(t)
	token := tokenRe.FindString(expect(t, e.cpost(t, "/ajustes/tokens", url.Values{"nombre": {"CLI"}, "dias": {"30"},
		"permiso": {"project.read", "user.read", "org.read"}, "alcance": {"todos"}}), 200, "Token «CLI»"))
	pool, seen := dbtest.Contado(t, e.pool(t))
	srv, err := web.New(ctx, config.Config{Mode: config.ModeSingle, BaseURL: "http://localhost:8080", OrgSlug: "equipo", OrgName: "Equipo",
		OrgPublic: true, SyncAll: true, DataDir: t.TempDir()}, pool, fakeJigd(t, t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	srv.Bootstrap(ctx)
	h := srv.Handler()
	call := func(path string) string {
		t.Helper()
		r := httptest.NewRequest(http.MethodGet, "http://localhost:8080"+path, nil)
		if strings.HasPrefix(path, "/api/") {
			r.Header.Set("Authorization", "Bearer "+token)
		} else {
			r.AddCookie(e.cookie)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", path, w.Code, w.Body.String())
		}
		return w.Body.String()
	}
	medir := func(path string) ([]string, string) {
		call(path) // la primera escribe lo que solo pasa una vez
		seen.Tomar("")
		body := call(path)
		return seen.Tomar(""), body
	}
	e.sql(t, `INSERT INTO users (handle, display_name) VALUES ('eva', 'Eva')`)
	e.sql(t, `INSERT INTO labels (org_id, name, color) SELECT id, 'medida', 'aa0000' FROM organizations WHERE slug = 'equipo'`)
	e.sql(t, `INSERT INTO org_autolinks (org_id, prefix, url_template) SELECT id, 'ORG-', 'https://ejemplo.test/org/<num>' FROM organizations WHERE slug = 'equipo'`)
	// crecer añade proyectos privados, cada uno con su issue etiquetado, su propuesta con la unión pedida y en verde, sus
	// referencias propias y destacado.
	crecer := func(desde, hasta int) {
		for _, q := range []string{
			`INSERT INTO projects (org_id, slug, name, jigd_project, visibility) SELECT o.id, 'var-' || n, 'var-' || n, 'var-' || n, 'private'
				FROM organizations o, generate_series($1::int, $2::int) n WHERE o.slug = 'equipo'`,
			`INSERT INTO project_autolinks (project_id, prefix, url_template) SELECT p.id, 'PRO-', 'https://ejemplo.test/' || p.slug || '/<num>'
				FROM generate_series($1::int, $2::int) n JOIN projects p ON p.slug = 'var-' || n`,
			`INSERT INTO issues (project_id, number, title, author_kind, author_name) SELECT p.id, 1, 'Asunto de ' || p.slug || ' PRO-7 ORG-3', 'user', 'eva'
				FROM generate_series($1::int, $2::int) n JOIN projects p ON p.slug = 'var-' || n`,
			`INSERT INTO label_applications (label_id, project_id, subject_kind, subject_key, applied_by) SELECT l.id, p.id, 'issue', '1', 'ana'
				FROM labels l, generate_series($1::int, $2::int) n JOIN projects p ON p.slug = 'var-' || n WHERE l.name = 'medida'`,
			`INSERT INTO proposals (project_id, number, title, base_tx, author_kind, author_id, author_name)
				SELECT p.id, 2, 'Propuesta de ' || p.slug || ' PRO-8', 1, 'user', u.id, 'eva'
				FROM users u, generate_series($1::int, $2::int) n JOIN projects p ON p.slug = 'var-' || n WHERE u.handle = 'eva'`,
			`INSERT INTO proposal_revisions (proposal_id, rev, base_tx, by_name, files) SELECT x.id, 1, 1, 'eva', 1
				FROM generate_series($1::int, $2::int) n JOIN projects p ON p.slug = 'var-' || n JOIN proposals x ON x.project_id = p.id`,
			`INSERT INTO proposal_checks (proposal_id, rev, name, state) SELECT x.id, 1, 'verde', 'ok'
				FROM generate_series($1::int, $2::int) n JOIN projects p ON p.slug = 'var-' || n JOIN proposals x ON x.project_id = p.id`,
			`INSERT INTO proposal_auto_merges (proposal_id, project_id, rev, title_hash, requested_by) SELECT x.id, p.id, 1, 'h', u.id
				FROM users u, generate_series($1::int, $2::int) n JOIN projects p ON p.slug = 'var-' || n JOIN proposals x ON x.project_id = p.id
				WHERE u.handle = 'eva'`,
			`INSERT INTO stars (project_id, user_id) SELECT p.id, u.id FROM users u, generate_series($1::int, $2::int) n
				JOIN projects p ON p.slug = 'var-' || n WHERE u.handle = 'ana'`,
		} {
			e.sql(t, q, desde, hasta)
		}
	}
	paths := []string{
		"/issues?q=is%3Aopen",
		"/propuestas?ver=todas",
		"/api/v1/projects?limit=100",
		"/api/v1/orgs/equipo/projects?limit=100",
		"/api/v1/user/stars?limit=100",
	}
	crecer(1, 2)
	pocas := map[string]int{}
	for _, path := range paths {
		asked, _ := medir(path)
		pocas[path] = len(asked)
	}
	crecer(3, 9)
	// Un solo cierre pendiente, sea lo que sea lo que apuntaran las altas.
	e.sql(t, `DELETE FROM jig_pending_closes`)
	e.sql(t, `INSERT INTO jig_pending_closes (jigd_project) VALUES ('var-2')`)
	bodies := map[string]string{}
	for _, path := range paths {
		var asked []string
		asked, bodies[path] = medir(path)
		t.Logf("%s: %d consultas con 2 proyectos, %d con 9", path, pocas[path], len(asked))
		if len(asked) > pocas[path] {
			t.Errorf("%s: %d consultas con 2 proyectos y %d con 9: algo se lee proyecto por proyecto", path, pocas[path], len(asked))
		}
	}

	// Lo que se contesta sigue siendo lo de cada proyecto.
	for path, want := range map[string][]string{
		paths[0]: {"Asunto de var-9", "medida", "https://ejemplo.test/var-9/7", "https://ejemplo.test/var-3/7", "https://ejemplo.test/org/3"},
		paths[1]: {"Propuesta de var-9", "https://ejemplo.test/var-9/8", textos.RevisionPropuestasPruebasVerde.En(idioma.ES), textos.RevisionPropuestasUnirCuandoPase.En(idioma.ES)},
	} {
		for _, w := range want {
			if !strings.Contains(bodies[path], w) {
				t.Errorf("%s: falta %s en %s", path, w, bodies[path])
			}
		}
	}
	if n := strings.Count(bodies[paths[1]], `class="prop-marca"`); n != 9 {
		t.Errorf("%s: %d marcas de comprobación, son 9", paths[1], n)
	}
	for _, path := range paths[2:] {
		if n := strings.Count(bodies[path], `"closing_in_jig":true`); n != 1 {
			t.Errorf("%s: %d proyectos con el cierre pendiente, es solo var-2: %s", path, n, bodies[path])
		}
	}

	// «Esperan respuesta»: un proyecto sin nada no añade consultas, y lo que hay en una sola cola de otro sale.
	const esperan = "/orgs/equipo/esperan"
	con, _ := medir(esperan)
	e.sql(t, `INSERT INTO projects (org_id, slug, name, jigd_project, visibility) SELECT o.id, 'quieto-' || n, 'quieto-' || n, 'quieto-' || n, 'private'
		FROM organizations o, generate_series(1, 7) n WHERE o.slug = 'equipo'`)
	mas, _ := medir(esperan)
	t.Logf("%s: %d consultas, %d con 7 proyectos sin nada más", esperan, len(con), len(mas))
	if len(mas) > len(con) {
		t.Errorf("%s: %d consultas y %d con 7 proyectos sin nada: se leen sus colas", esperan, len(con), len(mas))
	}
	e.sql(t, `INSERT INTO reports (target_kind, target_id, target_label, project_id, reason, created_at)
		SELECT 'project', id::text, 'x', id, 'spam', now() - interval '10 days' FROM projects WHERE slug = 'quieto-1'`)
	e.sql(t, `INSERT INTO held_contributions (project_id, author_id, kind, title, body, created_at)
		SELECT p.id, u.id, 'issue', 'zzretenido', 'texto', now() - interval '10 days' FROM projects p, users u WHERE p.slug = 'quieto-2' AND u.handle = 'eva'`)
	for _, w := range []string{"/equipo/quieto-1/moderacion", "zzretenido", "/equipo/quieto-2/en-espera"} {
		if body := call(esperan); !strings.Contains(body, w) {
			t.Errorf("%s: falta %s en %s", esperan, w, body)
		}
	}
}

// Quién contribuye, quién mantiene y los responsables de CODEOWNERS leen las cuentas juntas: con 9 no preguntan por más
// cuentas sueltas que con 2, y un responsable con su nombre de antes sigue saliendo con el de hoy.
func TestLasListasDeCuentasNoLeenUnaPorUna(t *testing.T) {
	ctx := t.Context()
	rules := "viejo/ @Antes-Uno\n"
	for n := 1; n <= 9; n++ {
		rules += fmt.Sprintf("dir%d/ @p-%d\n", n, n)
	}
	pool0 := dbtest.Pool(t)
	pool, seen := dbtest.Contado(t, pool0)
	cfg := config.Config{Mode: config.ModeSingle, BaseURL: "http://localhost:8080", OrgSlug: "equipo", OrgName: "Equipo", OrgPublic: true,
		SyncAll: true, DataDir: t.TempDir()}
	srv, err := web.New(ctx, cfg, pool, fakejigd.New(t, fakejigd.Repo{Project: "jig", Versions: []fakejigd.Version{{Agent: "ana", Motive: "crea",
		Task: "t1", Files: map[string]string{"CODEOWNERS": rules}}}}).Client)
	if err != nil {
		t.Fatal(err)
	}
	srv.Bootstrap(ctx)
	q := store.New(pool0)
	svc, _ := auth.New(pool0, q, cfg.BaseURL, false)
	e := &env{srv: srv, h: srv.Handler(), service: svc, q: q, pl: pool0}
	e.login(t)
	token := tokenRe.FindString(expect(t, e.cpost(t, "/ajustes/tokens", url.Values{"nombre": {"CLI"}, "dias": {"30"},
		"permiso": {"project.read", "project.settings", "project.land", "user.read", "org.read"}, "alcance": {"todos"}}), 200, "Token «CLI»"))
	get := func(path string) string {
		t.Helper()
		r := httptest.NewRequest(http.MethodGet, "http://localhost:8080"+path, nil)
		if strings.HasPrefix(path, "/api/") {
			r.Header.Set("Authorization", "Bearer "+token)
		} else {
			r.AddCookie(e.cookie)
		}
		w := httptest.NewRecorder()
		e.h.ServeHTTP(w, r)
		if w.Code != 200 {
			t.Fatalf("%s: %d %s", path, w.Code, w.Body.String())
		}
		return w.Body.String()
	}
	crecer := func(desde, hasta int) {
		for _, sql := range []string{
			`INSERT INTO users (handle, display_name) SELECT 'p-' || n, 'Persona ' || n FROM generate_series($1::int, $2::int) n`,
			`INSERT INTO users (handle, display_name, kind, responsible_user_id, agent_public) SELECT 'bot-' || n, 'Bot ' || n, 'agent', u.id, true
				FROM generate_series($1::int, $2::int) n JOIN users u ON u.handle = 'p-' || n`,
			`INSERT INTO issues (project_id, number, title, author_id, author_kind, author_name)
				SELECT p.id, k.base + n, 'Asunto ' || k.base + n, u.id, k.kind, u.handle FROM projects p CROSS JOIN generate_series($1::int, $2::int) n
				CROSS JOIN (VALUES ('p-', 'user', 300), ('bot-', 'agent', 400)) k(pre, kind, base) JOIN users u ON u.handle = k.pre || n WHERE p.slug = 'jig'`,
			`INSERT INTO org_members (org_id, user_id, role) SELECT o.id, u.id, 'owner' FROM organizations o, generate_series($1::int, $2::int) n
				JOIN users u ON u.handle = 'p-' || n WHERE o.slug = 'equipo'`,
		} {
			e.sql(t, sql, desde, hasta)
		}
	}
	paths := []string{
		"/api/v1/projects/equipo/jig/contributors?days=0",
		"/api/v1/projects/equipo/jig/maintainers",
		"/api/v1/projects/equipo/jig/codeowners",
		"/api/v1/projects/equipo/jig/land-status?path=dir1%2Fa&path=dir2%2Fa&path=viejo%2Fa",
		"/equipo/jig/archivo/CODEOWNERS",
	}
	sueltas := func(path string) (map[string]int, string) {
		get(path) // la primera escribe lo que solo pasa una vez
		seen.Tomar("")
		body := get(path)
		n := map[string]int{}
		for _, s := range seen.Tomar("") {
			for _, name := range []string{"GetUser", "GetUserByHandleLower", "GetUserByFormerHandle", "ListFormerOrgSlugs"} {
				if strings.Contains(s, "name: "+name+" ") {
					n[name]++
				}
			}
		}
		return n, body
	}
	crecer(1, 2)
	e.sql(t, `INSERT INTO renamed_names (kind, slug, subject) SELECT 'user', 'antes-uno', id FROM users WHERE handle = 'p-1'`)
	pocas := map[string]map[string]int{}
	for _, path := range paths {
		pocas[path], _ = sueltas(path)
	}
	crecer(3, 9)
	for path, want := range map[string][]string{
		paths[0]: {`"handle":"p-9"`, `"handle":"bot-9"`, `"responsible":"p-9"`},
		paths[1]: {`"user":"p-1"`, `"user":"p-9"`, `"handle":"p-9"`},
		paths[2]: {`"unknown_owners":[]`},
		paths[3]: {`"user":"p-1"`, `"user":"p-2"`},
		paths[4]: {"CODEOWNERS"},
	} {
		n, body := sueltas(path)
		t.Logf("%s: con 2 %v, con 9 %v", path, pocas[path], n)
		for name, got := range n {
			if got > pocas[path][name] {
				t.Errorf("%s: %s %d veces con 2 filas y %d con 9: algo se lee fila por fila", path, name, pocas[path][name], got)
			}
		}
		if n["GetUserByHandleLower"] > 0 || n["ListFormerOrgSlugs"] > 2 {
			t.Errorf("%s: los responsables se leen juntos: %v", path, n)
		}
		for _, w := range want {
			if !strings.Contains(body, w) {
				t.Errorf("%s: falta %s en %s", path, w, body)
			}
		}
	}
}
