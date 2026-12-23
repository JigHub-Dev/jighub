package api_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"jighub/internal/authz"
)

// El parte y el informe de un agente dicen cuánto corrieron las pruebas y las tareas del periodo y qué se desplegó; en el del
// agente, solo lo suyo, y también si en el proyecto no hizo otra cosa.
func TestParteConCorridasYDespliegues(t *testing.T) {
	f := setup(t)
	f.withToolsJig(t, jigAtascado)
	f.withIssues()
	ctx := context.Background()
	run := func(query string, args ...any) {
		t.Helper()
		if _, err := f.pool.Exec(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	f.botEnCerrado(t, "contributor")
	const verify = `INSERT INTO verify_runs (project_id, run_ms, ok, scope, tip, duration_ms)
		VALUES ($1, (extract(epoch FROM now() - make_interval(hours => $2)) * 1000)::bigint, $3, 'full', 1, $4)`
	run(verify, f.priv.ID, 1, true, 60000)
	run(verify, f.priv.ID, 2, false, 120000)
	run(verify, f.priv.ID, 100, false, 999000)
	const task = `INSERT INTO task_runs (project_id, task, tx, trigger_kind, actor_id, actor_name, state, duration_ms, started_at, finished_at)
		VALUES ($1, $2, 1, 'manual', $3, 'x', $4, $5, now() - interval '1 hour', now() - interval '30 minutes')`
	run(task, f.priv.ID, "probar", f.bot.ID, "failed", 30000)
	run(task, f.priv.ID, "lint", f.ana.ID, "ok", 90000)
	run(`INSERT INTO environments (project_id, name) VALUES ($1, 'produccion')`, f.priv.ID)
	const deploy = `INSERT INTO deployments (project_id, environment_id, tx, state, requested_by_id, requested_by)
		SELECT $1, id, $2, 'correcto', $3, $4 FROM environments WHERE project_id = $1`
	run(deploy, f.priv.ID, 7, f.bot.ID, f.bot.Handle)
	run(deploy, f.priv.ID, 8, f.ana.ID, "ana")

	ana := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.UserRead, authz.AccountSessions)
	read := func(path string) string {
		t.Helper()
		code, obj, _, _ := f.get(path, ana)
		raw, _ := json.Marshal(obj)
		if code != 200 {
			t.Fatalf("%s: %d %s", path, code, raw)
		}
		return string(raw)
	}
	all := read("/api/v1/projects/acme/cerrado/swarm/report")
	for _, s := range []string{"2 corridas de verificación, 1 en rojo, 3 min en total", "2 ejecuciones de tareas, 1 fallida, 2 min en total",
		"@7 en produccion: correcto", "@8 en produccion: correcto"} {
		if !strings.Contains(all, s) {
			t.Errorf("falta %q en %s", s, all)
		}
	}
	mine := read("/api/v1/agents/" + f.bot.Handle + "/report")
	for _, s := range []string{"1 ejecución de tareas, 1 fallida, 30 s en total", "@7 en produccion"} {
		if !strings.Contains(mine, s) {
			t.Errorf("falta %q en %s", s, mine)
		}
	}
	if strings.Contains(mine, "@8 en produccion") || strings.Contains(mine, "corridas de verificación") {
		t.Errorf("en el informe del agente va solo lo suyo: %s", mine)
	}
}
