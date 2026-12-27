package web_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"jighub/internal/config"
	"jighub/internal/dbtest"
	"jighub/internal/jigd"
	"jighub/internal/web"
)

// Estadísticas, Incidentes (lista e incidente), Espacio y Pedido no van más veces a la base por haber más cambios, incidentes,
// organizaciones, sub-issues o archivos dejados.
func TestEstadisticasIncidentesEspacioPedidoIdas(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	e.login(t)
	pool, count := dbtest.Contado(t, e.pool(t))
	cfg := config.Config{Mode: config.ModeSingle, BaseURL: "http://localhost:8080", OrgSlug: "equipo", OrgName: "Equipo", OrgPublic: true, SyncAll: true, DataDir: t.TempDir()}
	n := 1
	servidor := func() *web.Server {
		srv, err := web.New(ctx, cfg, pool, fakeJigd(t, t.TempDir()))
		if err != nil {
			t.Fatal(err)
		}
		lastJigd.mu.Lock()
		lastJigd.hook = func(op string, _ map[string]any) (any, *jigd.Error, bool) { return incidentesFalsos(op, n) }
		lastJigd.mu.Unlock()
		srv.Bootstrap(ctx)
		return srv
	}
	servidor() // crea el proyecto
	const jig = `(SELECT id FROM projects WHERE slug = 'jig')`
	const ana = `(SELECT id FROM users WHERE handle = 'ana')`
	// El pedido #1, con el automático que empieza en @201: los dos crecen con las mismas filas.
	e.sql(t, `INSERT INTO issues (project_id, number, title, author_kind, author_id, author_name) VALUES (`+jig+`, 1, 'El pedido', 'user', `+ana+`, 'ana')`)
	crecerDatos := func(desde, hasta int) {
		for _, q := range []string{
			`INSERT INTO users (handle, display_name, kind, responsible_user_id, created_by) SELECT 'bot-' || n, 'Bot ' || n, 'agent', ` + ana + `, ` + ana + `
				FROM generate_series($1::int, $2::int) n`,
			// Cambios sueltos (uno por agente) y los del pedido (todos del mismo), con la mitad deshechos.
			`INSERT INTO trunk_index (project_id, tx, parent, kind, agent, human, motive, task, folder, files, has_notes, landed_at)
				SELECT ` + jig + `, 100 + n, 99 + n, 'land', 'bot-' || n, 'ana', 'motivo ' || n, 't', 'f', 1, false, now() - interval '1 hour' FROM generate_series($1::int, $2::int) n`,
			`INSERT INTO trunk_index (project_id, tx, parent, kind, agent, human, motive, task, folder, files, has_notes, landed_at)
				SELECT ` + jig + `, 200 + n, 199 + n, 'land', 'robot', 'ana', 'arregla #' || n, 'Una tarea ' || n, 'f', 1, false, now() FROM generate_series($1::int, $2::int) n`,
			`INSERT INTO trunk_index (project_id, tx, parent, kind, of_tx, agent, human, motive, task, folder, files, has_notes, landed_at)
				SELECT ` + jig + `, 300 + n, 299 + n, 'revert', 200 + n, 'jigd', 'ana', 'reversión', 't', 'f', 1, false, now() FROM generate_series($1::int, $2::int) n WHERE n % 2 = 0 OR n = 1`,
			`INSERT INTO issues (project_id, number, title, author_kind, author_id, author_name)
				SELECT ` + jig + `, n + 1, 'Parte ' || n, 'user', ` + ana + `, 'ana' FROM generate_series($1::int, $2::int) n`,
			`INSERT INTO issue_parents (child_id, parent_id, created_by) SELECT c.id, r.id, 'ana' FROM generate_series($1::int, $2::int) n
				JOIN issues c ON c.project_id = ` + jig + ` AND c.number = n + 1 JOIN issues r ON r.project_id = ` + jig + ` AND r.number = 1`,
			`INSERT INTO issue_land_links (project_id, issue_project_id, issue_number, tx, rel) SELECT ` + jig + `, ` + jig + `, n + 1, 200 + n, 'fixes' FROM generate_series($1::int, $2::int) n`,
			// Lo dejado: notas, hasta el máximo de un pedido, en el issue y en el primer cambio.
			`INSERT INTO request_files (project_id, issue_number, name, bytes, created_by, owner_id, created_by_name)
				SELECT ` + jig + `, 1, 'nota-' || n || '.md', 6, ` + ana + `, ` + ana + `, 'ana' FROM generate_series($1::int, $2::int) n WHERE n <= 18`,
			`INSERT INTO request_file_versions (file_id, project_id, rev, data, by_name) SELECT id, project_id, 1, convert_to('# nota', 'UTF8'), 'ana' FROM request_files f
				WHERE NOT EXISTS (SELECT 1 FROM request_file_versions v WHERE v.file_id = f.id) AND $1::int <= $2::int`,
			`INSERT INTO proposals (project_id, number, title, base_tx, author_kind, author_id, author_name)
				SELECT ` + jig + `, n, 'Arregla #' || (n + 1), 3, 'user', ` + ana + `, 'ana' FROM generate_series($1::int, $2::int) n`,
			`INSERT INTO request_files (project_id, change_tx, name, bytes, created_by, owner_id, created_by_name)
				SELECT ` + jig + `, 201, 'hecho-' || n || '.md', 6, ` + ana + `, ` + ana + `, 'ana' FROM generate_series($1::int, $2::int) n WHERE n <= 18`,
			`INSERT INTO request_file_versions (file_id, project_id, rev, data, by_name) SELECT id, project_id, 1, convert_to('# hecho', 'UTF8'), 'ana' FROM request_files f
				WHERE NOT EXISTS (SELECT 1 FROM request_file_versions v WHERE v.file_id = f.id) AND $1::int <= $2::int`,
			`INSERT INTO proposal_revisions (proposal_id, rev, base_tx, by_name) SELECT p.id, 1, 3, 'ana' FROM generate_series($1::int, $2::int) n JOIN proposals p ON p.number = n`,
			`INSERT INTO proposal_changes (revision_id, position, path, op, diff) SELECT v.id, 1, 'a.go', 'modify', '+x' FROM generate_series($1::int, $2::int) n
				JOIN proposals p ON p.number = n JOIN proposal_revisions v ON v.proposal_id = p.id`,
			// Incidentes: dueño y nota de cada uno, y notas del primero.
			`INSERT INTO incident_owners (project_id, incident_id, user_id) SELECT ` + jig + `, n, ` + ana + ` FROM generate_series($1::int, $2::int) n`,
			`INSERT INTO incident_notes (project_id, incident_id, author_id, body) SELECT ` + jig + `, n, ` + ana + `, 'nota ' || n FROM generate_series($1::int, $2::int) n`,
			`INSERT INTO incident_notes (project_id, incident_id, author_id, body) SELECT ` + jig + `, 1000, u.id, 'por ' || u.handle
				FROM generate_series($1::int, $2::int) n JOIN users u ON u.handle = 'bot-' || n`,
			// Espacio: otras organizaciones de ana, cada una con su proyecto, y versiones, paquetes y ejecuciones.
			`INSERT INTO organizations (slug, name) SELECT 'otra-' || n, 'Otra ' || n FROM generate_series($1::int, $2::int) n`,
			`INSERT INTO org_members (org_id, user_id, role) SELECT o.id, ` + ana + `, 'owner' FROM generate_series($1::int, $2::int) n JOIN organizations o ON o.slug = 'otra-' || n`,
			`INSERT INTO projects (org_id, slug, name, jigd_project) SELECT o.id, 'p' || n, 'P ' || n, 'otra-' || n FROM generate_series($1::int, $2::int) n JOIN organizations o ON o.slug = 'otra-' || n`,
			`INSERT INTO org_origins (organization_id, created_by) SELECT o.id, ` + ana + ` FROM generate_series($1::int, $2::int) n JOIN organizations o ON o.slug = 'otra-' || n`,
			`INSERT INTO releases (project_id, tag, tx, title, created_by) SELECT p.id, 'v' || n, 1, 'V ' || n, 'ana' FROM generate_series($1::int, $2::int) n, projects p WHERE p.slug IN ('jig', 'p' || n)`,
			`INSERT INTO release_assets (release_id, format, name, state, size) SELECT r.id, 'zip', 'a.zip', 'ready', 100 FROM releases r, generate_series($1::int, $2::int) n WHERE r.tag = 'v' || n`,
			`INSERT INTO task_runs (project_id, task, tx, trigger_kind, state, log_bytes, finished_at)
				SELECT p.id, 'tarea', 3, 'manual', 'ok', 100, now() FROM generate_series($1::int, $2::int) n, projects p WHERE p.slug IN ('jig', 'p' || n)`,
		} {
			e.sql(t, q, desde, hasta)
		}
	}
	crecerDatos(1, 1)
	// Lo que Espacio no debe cambiar por preguntar a la vez: dos organizaciones que gastan el espacio de ana, una donde ya no
	// está y otra donde solo mantiene (ve, pero no borra).
	for _, q := range []string{
		`INSERT INTO organizations (slug, name) VALUES ('ajena', 'Ajena'), ('de-miembra', 'De miembra')`,
		`INSERT INTO org_origins (organization_id, created_by) SELECT id, ` + ana + ` FROM organizations WHERE slug IN ('ajena', 'de-miembra')`,
		`INSERT INTO org_members (org_id, user_id, role) SELECT id, ` + ana + `, 'maintainer' FROM organizations WHERE slug = 'de-miembra'`,
		`INSERT INTO projects (org_id, slug, name, jigd_project) SELECT id, 'secreto', 'Secreto', 'ajena-secreto' FROM organizations WHERE slug = 'ajena'`,
		`INSERT INTO projects (org_id, slug, name, jigd_project) SELECT id, 'comun', 'Comun', 'comun' FROM organizations WHERE slug = 'de-miembra'`,
		`INSERT INTO project_roles (org_id, project_id, user_id, role, created_by) SELECT org_id, id, ` + ana + `, 'maintainer', ` + ana + ` FROM projects WHERE slug = 'comun'`,
		`INSERT INTO proposals (project_id, number, title, base_tx, author_kind, author_id, author_name)
			SELECT id, 1, 'titulo-reservado', 3, 'user', ` + ana + `, 'ana' FROM projects WHERE slug = 'secreto'`,
		`INSERT INTO proposal_revisions (proposal_id, rev, base_tx, by_name) SELECT id, 1, 3, 'ana' FROM proposals WHERE title = 'titulo-reservado'`,
		`INSERT INTO proposal_changes (revision_id, position, path, op, diff) SELECT v.id, 1, 'a.go', 'modify', '+x' FROM proposal_revisions v
			JOIN proposals p ON p.id = v.proposal_id WHERE p.title = 'titulo-reservado'`,
	} {
		e.sql(t, q)
	}
	// La punta va por delante de todos los cambios sembrados, ya indexados: así las páginas pintan sus filas.
	e.sql(t, `INSERT INTO trunk_index_state (project_id, indexed_tip) VALUES (`+jig+`, 400) ON CONFLICT (project_id) DO UPDATE SET indexed_tip = 400`)

	paginas := []string{"/equipo/jig/estadisticas", "/equipo/jig/incidentes", "/equipo/jig/incidentes/vivo", "/equipo/jig/incidentes/1000",
		"/ajustes/espacio", "/equipo/jig/ajustes/espacio", "/equipo/jig/pedido/1", "/equipo/jig/pedido-auto/201"}
	type medida struct {
		consultas, idas int
		cuerpo          string
	}
	medir := func() map[string]medida {
		out := map[string]medida{}
		for _, path := range paginas {
			get := func() string {
				r := httptest.NewRequest(http.MethodGet, "http://localhost:8080"+path, nil)
				r.AddCookie(e.cookie)
				if strings.HasSuffix(path, "/vivo") {
					r.Header.Set("HX-Request", "true")
				} else {
					r.Header.Set("Accept", "text/html")
				}
				w := httptest.NewRecorder()
				e.h.ServeHTTP(w, r)
				return expect(t, w, http.StatusOK)
			}
			e.h = servidor().Handler()
			get()                      // pone al día el índice
			e.h = servidor().Handler() // y se mide en otro, sin nada guardado de antes
			count.Tomar("")
			antes := count.Idas()
			body := get()
			idas := count.Idas() - antes
			out[path] = medida{len(count.Tomar("")), idas, body}
		}
		return out
	}
	pocos := medir()
	crecerDatos(2, 20)
	n = 20
	muchos := medir()
	for _, path := range paginas {
		a, b := pocos[path], muchos[path]
		t.Logf("%s: %d consultas en %d idas; con veinte veces más, %d en %d", path, a.consultas, a.idas, b.consultas, b.idas)
		if b.idas > a.idas {
			t.Errorf("%s: %d idas con veinte veces más de todo, y eran %d", path, b.idas, a.idas)
		}
	}
	for path, want := range map[string]string{"/equipo/jig/pedido/1": "nota-18.md", "/equipo/jig/pedido-auto/201": "/cambio/220", "/equipo/jig/incidentes/1000": "por bot-20",
		"/ajustes/espacio": "otra-20/p20", "/equipo/jig/incidentes": "#20"} {
		if !strings.Contains(muchos[path].cuerpo, want) {
			t.Errorf("%s: falta %q; la medida no vale", path, want)
		}
	}
	for _, m := range []map[string]medida{pocos, muchos} {
		body := m["/ajustes/espacio"].cuerpo
		for _, want := range []string{"de-miembra/comun", `href="/otra-1/p1/ajustes/avanzado#bor-t"`} {
			if !strings.Contains(body, want) {
				t.Errorf("Espacio: falta %q", want)
			}
		}
		for _, hidden := range []string{"ajena/secreto", "titulo-reservado", `href="/de-miembra/comun/ajustes/avanzado#bor-t"`} {
			if strings.Contains(body, hidden) {
				t.Errorf("Espacio: no debería salir %q", hidden)
			}
		}
	}
}

// incidentesFalsos es un jig con n incidentes cerrados, cada uno con su reversión, y uno abierto con n sospechosos.
func incidentesFalsos(op string, n int) (any, *jigd.Error, bool) {
	if op == "folders" {
		return map[string]any{"project": "jig", "tip": 400, "folders": []any{},
			"trunk": map[string]any{"tip": 400, "green": 1, "green_full": 1, "green_scope": "full", "incident": nil, "verifying": false}}, nil, true
	}
	if op != "verify_status" {
		return nil, nil, false
	}
	now := time.Now().UnixMilli()
	var history, reverts []any
	var suspects []int
	for i := 1; i <= n; i++ {
		suspects = append(suspects, 100+i)
		history = append(history, map[string]any{"id": i, "reason": "tests", "opened_ms": now - int64(i)*3600000, "closed_ms": now - int64(i)*3600000 + 60000,
			"suspects": []int{100 + i}, "tests": []string{"p"}})
		reverts = append(reverts, map[string]any{"incident_id": i, "tx": 200 + i, "revert_tx": 300 + i, "kind": "reverted", "agent": "ana", "motive": "x",
			"summary": "falló", "tests": []string{}, "time_ms": now})
	}
	return map[string]any{"enabled": true, "mode": "manual", "tip": 3, "green": map[string]any{"tx": 1, "time_ms": now}, "history": history, "reverts": reverts,
		"incident": map[string]any{"id": 1000, "reason": "tests", "opened_ms": now - 1000, "suspects": suspects, "tests": []string{"p"},
			"responsible": map[string]any{"agent": "bot-1", "folder": "f", "motive": "m", "task": "t", "tx": 101}}}, nil, true
}
