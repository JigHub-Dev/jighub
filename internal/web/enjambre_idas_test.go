package web_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"jighub/internal/config"
	"jighub/internal/dbtest"
	"jighub/internal/jigd"
	"jighub/internal/web"
)

// Enjambre, Verificación y Tareas no van más veces a la base por haber más agentes, tareas o cambios.
func TestEnjambreVerificacionTareasIdas(t *testing.T) {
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
		lastJigd.hook = func(op string, _ map[string]any) (any, *jigd.Error, bool) { return enjambreFalso(op, n) }
		lastJigd.mu.Unlock()
		srv.Bootstrap(ctx)
		return srv
	}
	e.sql(t, `INSERT INTO runners (org_id, owner_user_id, name, jkt, public_jwk, machine_os) SELECT o.id, u.id, 'caja', 'huella-caja', '{}', 'linux'
		FROM organizations o, users u WHERE o.slug = 'equipo' AND u.handle = 'ana'`)
	servidor() // crea el proyecto
	for _, q := range []string{
		`INSERT INTO runner_projects (runner_id, project_id, added_by) SELECT r.id, p.id, r.owner_user_id FROM runners r, projects p WHERE p.slug = 'jig'`,
		`INSERT INTO task_secret_runners (project_id, runner_id, added_by) SELECT p.id, r.id, r.owner_user_id FROM runners r, projects p WHERE p.slug = 'jig'`,
		`INSERT INTO task_runs (project_id, task, tx, trigger_kind, state, job_id, started_at) SELECT id, 'tarea-001', 3, 'manual', 'running', 'j1', now() FROM projects WHERE slug = 'jig'`,
	} {
		e.sql(t, q)
	}
	var run string
	if err := e.pl.QueryRow(ctx, `SELECT id::text FROM task_runs`).Scan(&run); err != nil {
		t.Fatal(err)
	}
	crecerEnjambre := func(desde, hasta int) {
		for _, q := range []string{
			`INSERT INTO users (handle, display_name, kind, responsible_user_id, created_by) SELECT 'bot-' || n, 'Bot ' || n, 'agent', u.id, u.id
				FROM users u, generate_series($1::int, $2::int) n WHERE u.handle = 'ana'`,
			`INSERT INTO agent_limits (agent_id, per_hour) SELECT u.id, 5 FROM generate_series($1::int, $2::int) n JOIN users u ON u.handle = 'bot-' || n`,
			`INSERT INTO trunk_index (project_id, tx, parent, kind, agent, human, motive, task, folder, files, has_notes, landed_at)
				SELECT p.id, 100 + n, 99 + n, 'land', 'bot-' || n, 'ana', 'motivo ' || n, 't', 'f', 1, false, now() FROM projects p, generate_series($1::int, $2::int) n WHERE p.slug = 'jig'`,
			`INSERT INTO events (project_id, org_id, kind, title, data, dedupe_key) SELECT p.id, p.org_id, 'project.renamed', 'Renombrado ' || n,
				jsonb_build_object('actor_id', u.id), 'idas-' || n FROM projects p, generate_series($1::int, $2::int) n JOIN users u ON u.handle = 'bot-' || n WHERE p.slug = 'jig'`,
			`INSERT INTO token_budgets (project_id, account_id, period, tokens, since) SELECT p.id, u.id, 'day', 100, now()
				FROM projects p, generate_series($1::int, $2::int) n JOIN users u ON u.handle = 'bot-' || n WHERE p.slug = 'jig'`,
			`INSERT INTO task_accepts (project_id, task, fingerprint, accepted_tx, accepted_by) SELECT p.id, 'tarea-' || lpad(n::text, 3, '0'), 'vieja', 3, u.id
				FROM projects p, users u, generate_series($1::int, $2::int) n WHERE p.slug = 'jig' AND u.handle = 'ana' AND n % 2 = 0`,
			`INSERT INTO task_runs (project_id, task, tx, trigger_kind, state, finished_at)
				SELECT p.id, 'tarea-' || lpad(n::text, 3, '0'), 3, 'manual', 'ok', now() FROM projects p, generate_series($1::int, $2::int) n WHERE p.slug = 'jig'`,
		} {
			e.sql(t, q, desde, hasta)
		}
	}
	crecerEnjambre(1, 1)

	paginas := []string{"/enjambre", "/enjambre/vivo", "/verificacion", "/verificacion/vivo", "/tareas", "/tareas/ejecuciones", "/tareas/ejecuciones/" + run, "/tareas/ejecuciones/" + run + "/vivo"}
	type medida struct {
		idas    int
		pedidas []string
	}
	medir := func() map[string]medida {
		out := map[string]medida{}
		for _, path := range paginas {
			get := func() {
				r := httptest.NewRequest(http.MethodGet, "http://localhost:8080/equipo/jig"+path, nil)
				r.AddCookie(e.cookie)
				if strings.HasSuffix(path, "/vivo") {
					r.Header.Set("HX-Request", "true")
				} else {
					r.Header.Set("Accept", "text/html")
				}
				w := httptest.NewRecorder()
				e.h.ServeHTTP(w, r)
				expect(t, w, http.StatusOK)
			}
			e.h = servidor().Handler()
			get()                      // pone al día el índice
			e.h = servidor().Handler() // y se mide en otro, sin nada guardado de antes
			count.Tomar("")
			get()
			idas := count.Idas()
			out[path] = medida{idas, count.Tomar("")}
		}
		return out
	}
	pocos := medir()
	crecerEnjambre(2, 20)
	n = 20
	muchos := medir()
	for _, path := range paginas {
		a, b := pocos[path], muchos[path]
		name := strings.Replace(path, run, "{id}", 1)
		t.Logf("%s: %d consultas en %d idas; con veinte veces más, %d en %d", name, len(a.pedidas), a.idas, len(b.pedidas), b.idas)
		if b.idas > a.idas {
			var names []string
			for _, q := range b.pedidas {
				line, _, _ := strings.Cut(q, "\n")
				names = append(names, line)
			}
			t.Errorf("%s: %d idas con veinte veces más de todo, y eran %d\n%s", name, b.idas, a.idas, strings.Join(names, "\n"))
		}
	}
}

// enjambreFalso es un jig con n carpetas ocupadas, n tareas y n cambios por decidir o sospechosos.
func enjambreFalso(op string, n int) (any, *jigd.Error, bool) {
	var list, held []any
	var suspects []int
	for i := 1; i <= n; i++ {
		switch op {
		case "folders":
			list = append(list, map[string]any{"folder": fmt.Sprintf("jig-%02d", i), "state": "busy", "agent": fmt.Sprintf("bot-%d", i), "base_tx": 3, "paths": []string{"a.go"}})
		case "task_list":
			list = append(list, map[string]any{"name": fmt.Sprintf("tarea-%03d", i), "table": map[string]any{"run": "true", "on": []string{"land"}}})
		case "verify_status":
			held = append(held, map[string]any{"tx": 100 + i, "agent": "bot-1", "tests": []string{"p"}, "still_red": true, "time_ms": 1})
			suspects = append(suspects, 100+i)
		}
	}
	switch op {
	case "job_status":
		return map[string]any{"state": "running"}, nil, true
	case "folders":
		return map[string]any{"project": "jig", "tip": 3, "folders": list,
			"trunk": map[string]any{"tip": 3, "green": 1, "green_full": 1, "green_scope": "full", "incident": nil, "verifying": false}}, nil, true
	case "task_list":
		return map[string]any{"tx": 3, "tasks": list}, nil, true
	case "verify_status":
		return map[string]any{"enabled": true, "mode": "manual", "tip": 3, "held": held,
			"incident": map[string]any{"id": 1, "reason": "tests", "opened_ms": 1, "suspects": suspects, "tests": []string{"p"}}}, nil, true
	}
	return nil, nil, false
}
