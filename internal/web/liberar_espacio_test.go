package web_test

import (
	"net/url"
	"os"
	"path/filepath"
	"testing"

	"github.com/google/uuid"
)

// Liberar espacio: quien administra borra lo antiguo, primero solo los archivos y luego la ejecución; nadie más, y ningún token.
func TestLiberarEspacioDeEjecuciones(t *testing.T) {
	r := newRevision(t, map[string]any{"run": "true"})
	old := r.lanzar(r.ana, "revisar")
	r.acaba(old, 0)
	recent := r.lanzar(r.ana, "revisar")
	r.acaba(recent, 0)
	r.sql(t, `UPDATE task_runs SET created_at = now() - interval '40 days' WHERE id = $1`, old.ID)
	dir := filepath.Join(r.srv.TaskRuns().DataDir, "runs", r.proj.ID.String(), old.ID.String())
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	var disk string
	for _, id := range []uuid.UUID{old.ID, recent.ID} {
		var file uuid.UUID
		if err := r.pl.QueryRow(r.ctx, `INSERT INTO task_run_files (org_id, run_id, path, size, sha256) VALUES ($1, $2, 'informe', 100, 'x') RETURNING id`,
			r.proj.OrgID, id).Scan(&file); err != nil {
			t.Fatal(err)
		}
		if id == old.ID {
			disk = filepath.Join(dir, file.String())
		}
		r.sql(t, `INSERT INTO task_run_log (org_id, run_id, pos, data) VALUES ($1, $2, 900, 'xx')`, r.proj.OrgID, id)
	}
	if err := os.WriteFile(disk, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	const (
		page    = "/equipo/jig/ajustes/espacio"
		free    = page + "/liberar"
		propose = "/api/v1/projects/equipo/jig/space/cleanup?days=30&files_only=true"
	)
	files := func() int { return r.cuenta(t, `SELECT count(*) FROM task_run_files`) }

	// Un token mira y propone; sin project.settings no, y sin credencial tampoco.
	admin := r.newToken(t, "ajustes", "project.read", "project.settings")
	code, got := r.api(t, propose, admin)
	if code != 200 || got["runs"] != float64(1) || got["files"] != float64(1) || got["frees_bytes"] != float64(100) {
		t.Fatalf("propuesta: %d %v", code, got)
	}
	if code, _ := r.api(t, propose, r.newToken(t, "lectura", "project.read")); code != 403 {
		t.Fatalf("token sin project.settings: %d", code)
	}
	if code, _ := r.api(t, propose, ""); code != 401 {
		t.Fatalf("anónimo: %d", code)
	}
	form := url.Values{"dias": {"30"}, "que": {"archivos"}, "confirmar": {"si"}}
	ana := r.cookie
	r.cookie = nil
	r.post(t, free, form, map[string]string{"Authorization": "Bearer " + admin, "Origin": origin})
	if files() != 2 {
		t.Fatal("un token borró")
	}

	bea := r.colaboradora()
	r.sessionFor(t, bea.ID)
	r.postForm(t, free, form)
	if files() != 2 {
		t.Fatal("borró quien no administra")
	}

	r.cookie = ana
	expect(t, r.get(t, page+"?dias=30&que=archivos"), 200, "Se borrarían 1 archivo de 1 ejecución", "Borrar para siempre")
	expect(t, r.postForm(t, free, url.Values{"dias": {"30"}, "que": {"archivos"}}), 303) // sin la casilla
	expect(t, r.postForm(t, free, url.Values{"dias": {"-1"}, "que": {"archivos"}, "confirmar": {"si"}}), 303)
	if files() != 2 {
		t.Fatal("borró sin confirmar o con días que no valen")
	}

	expect(t, r.postForm(t, free, form), 303)
	if files() != 1 || taskRows(t, r.env, "true") != 2 || r.cuenta(t, `SELECT count(*) FROM task_run_log WHERE run_id = $1`, old.ID) == 0 {
		t.Fatal("solo tenían que irse los archivos de la antigua")
	}
	if _, err := os.Stat(disk); !os.IsNotExist(err) {
		t.Fatalf("el archivo sigue en el disco: %v", err)
	}
	form.Set("que", "ejecuciones")
	expect(t, r.postForm(t, free, form), 303)
	if taskRows(t, r.env, "true") != 1 || taskRows(t, r.env, "id = '"+recent.ID.String()+"'") != 1 || files() != 1 {
		t.Fatal("tenía que irse solo la antigua")
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("la carpeta sigue: %v", err)
	}
	if n := r.cuenta(t, `SELECT count(*) FROM audit_events WHERE action = 'task.runs.freed'`); n != 2 {
		t.Fatalf("auditoría: %d", n)
	}
}
