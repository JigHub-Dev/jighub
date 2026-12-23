package web_test

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/google/uuid"
)

// Un proyecto en cuarentena no sale: ni el zip (ni el ya preparado, ni el que esperaba en la cola, ni uno nuevo) ni nada suyo
// en «Descargar mis datos».
func TestProyectoEnCuarentenaNoSeExporta(t *testing.T) {
	e := exportEnv(t)
	ana := mustUser(t, e, "ana")
	e.sql(t, `INSERT INTO conv_comments (project_id, subject_kind, subject_key, author_kind, author_name, author_id, body)
		SELECT id, 'land', '1', 'user', 'ana', $1, 'comentario-en-cuarentena' FROM projects WHERE slug = 'jig'`, ana.ID)
	e.sql(t, `INSERT INTO incident_notes (project_id, incident_id, author_id, body)
		SELECT id, 7, $1, 'nota-en-cuarentena' FROM projects WHERE slug = 'jig'`, ana.ID)
	e.sql(t, `INSERT INTO path_watches (project_id, user_id, path, tx) SELECT id, $1, 'ruta/en-cuarentena.go', 1 FROM projects WHERE slug = 'jig'`, ana.ID)
	e.sql(t, `INSERT INTO security_reports (project_id, reporter_id, reporter_name, title, body)
		SELECT id, $1, 'ana', 'reporte-en-cuarentena', 'detalle-en-cuarentena' FROM projects WHERE slug = 'jig'`, ana.ID)

	suyo := []string{"comentario-en-cuarentena", "nota-en-cuarentena", "ruta/en-cuarentena.go", "reporte-en-cuarentena",
		"detalle-en-cuarentena", "equipo/jig"}
	expect(t, e.get(t, "/ajustes/datos/descargar"), 200, suyo...)

	ready := e.pedirExportacion(t)
	if w := e.post(t, expBase, url.Values{}, nil); w.Code != http.StatusSeeOther {
		t.Fatalf("pedir otra: %d %s", w.Code, body(w))
	}
	var queued string
	if err := e.pl.QueryRow(context.Background(), `SELECT id FROM project_exports WHERE id <> $1`, ready).Scan(&queued); err != nil {
		t.Fatal(err)
	}

	e.sql(t, `UPDATE projects SET quarantined_at = now() WHERE slug = 'jig'`)

	if w := e.get(t, expBase+"/run/"+ready); w.Code == http.StatusOK {
		t.Errorf("se descarga el zip ya preparado: %d", w.Code)
	}
	// El trabajo que esperaba no prepara nada, salga como salga.
	_ = e.srv.ProjectExports().Run(context.Background(), uuid.MustParse(queued))
	if got := e.estadoDeExportacion(t, queued); got == "ready" {
		t.Error("el trabajo en cola preparó el zip")
	}
	var before, after int
	count := `SELECT count(*) FROM project_exports`
	if err := e.pl.QueryRow(context.Background(), count).Scan(&before); err != nil {
		t.Fatal(err)
	}
	e.post(t, expBase, url.Values{}, nil)
	if err := e.pl.QueryRow(context.Background(), count).Scan(&after); err != nil {
		t.Fatal(err)
	}
	if after != before {
		t.Errorf("se puede pedir una exportación nueva: %d -> %d", before, after)
	}

	raw := expect(t, e.get(t, "/ajustes/datos/descargar"), 200)
	for _, no := range suyo {
		if strings.Contains(raw, no) {
			t.Errorf("el archivo no debe llevar %q", no)
		}
	}
}
