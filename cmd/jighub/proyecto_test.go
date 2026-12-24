package main

import (
	"context"
	"errors"
	"strings"
	"testing"

	"jighub/internal/cambiomotor"
	"jighub/internal/dbtest"
	"jighub/internal/jigd"
	"jighub/internal/jigdtest"
	"jighub/internal/web"
)

func TestAdminProyectoMotor(t *testing.T) {
	pool := dbtest.Pool(t)
	jd := jigdtest.Start(t)
	old := jd.NewProject(map[string]string{"README.md": "# viejo\n"})
	c := jigd.New(jd.Socket)
	ctx := context.Background()
	viejo, err := c.ProjectInfo(ctx, old)
	if err != nil {
		t.Fatal(err)
	}
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO organizations (slug, name) VALUES ('casa', 'Casa')`)
	exec(`INSERT INTO projects (org_id, slug, name, jigd_project, visibility, jigd_project_id, jigd_created_ms)
		SELECT id, 'demo', 'Demo', $1, 'private', $2, $3 FROM organizations WHERE slug = 'casa'`, old, viejo.ProjectID, viejo.CreatedUnixMs)
	exec(`INSERT INTO trunk_index_state (project_id, indexed_tip) SELECT id, 1 FROM projects`)
	exec(`INSERT INTO land_diary_cursor (project_id, seq) SELECT id, 7 FROM projects`)

	fila := func() (name, id string) {
		t.Helper()
		if err := pool.QueryRow(ctx, `SELECT jigd_project, COALESCE(jigd_project_id, '') FROM projects WHERE slug = 'demo'`).Scan(&name, &id); err != nil {
			t.Fatal(err)
		}
		return name, id
	}
	cuantos := func(table string) (n int) {
		t.Helper()
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM `+table).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	orden := func(name string, confirm bool) (string, error) {
		var out strings.Builder
		err := cambiarMotor(ctx, pool, c, web.JigdSink(c), "casa", "demo", name, confirm, &out)
		return out.String(), err
	}

	// El ensayo no cambia nada, ni en la base ni en jig.
	s, err := orden("demo-nuevo", false)
	if err != nil || !strings.Contains(s, "ENSAYO") || !strings.Contains(s, "land_diary_cursor: 1") {
		t.Fatalf("ensayo: %v\n%s", err, s)
	}
	if name, id := fila(); name != old || id != viejo.ProjectID || cuantos("land_diary_cursor") != 1 {
		t.Errorf("el ensayo cambió algo: %s %s", name, id)
	}
	if _, err := c.ProjectInfo(ctx, "demo-nuevo"); !jigd.IsNotFound(err) {
		t.Errorf("el ensayo creó el proyecto: %v", err)
	}

	// Con un comentario en un cambio se para y no cambia nada.
	exec(`INSERT INTO conv_comments (project_id, subject_kind, subject_key, author_kind, author_name, body)
		SELECT id, 'land', '1', 'user', 'ana', 'ojo' FROM projects`)
	if s, err = orden("demo-nuevo", true); !errors.Is(err, cambiomotor.ErrBlocked) || !strings.Contains(s, "líneas: 1") {
		t.Fatalf("con comentario: %v\n%s", err, s)
	}
	if name, _ := fila(); name != old || cuantos("trunk_index_state") != 1 {
		t.Errorf("parado, pero cambió: %s", name)
	}
	exec(`DELETE FROM conv_comments`)

	// Confirmar cambia el proyecto y su huella, conserva la fila y vacía lo derivado; al revés vuelve.
	s, err = orden("demo-nuevo", true)
	if err != nil || !strings.Contains(s, "Para volver: jighub admin proyecto motor casa/demo "+old+" --confirmar") || strings.Contains(s, "Aviso:") {
		t.Fatalf("confirmar: %v\n%s", err, s)
	}
	nuevo, err := c.ProjectInfo(ctx, "demo-nuevo")
	if err != nil {
		t.Fatal(err)
	}
	if name, id := fila(); name != "demo-nuevo" || id != nuevo.ProjectID {
		t.Errorf("fila: %s %s, jig %s", name, id, nuevo.ProjectID)
	}
	if cuantos("trunk_index_state") != 0 || cuantos("land_diary_cursor") != 0 || cuantos("projects") != 1 {
		t.Error("no vació lo derivado")
	}
	if cuantos("audit_events WHERE action = 'project.jig.replaced'") != 1 {
		t.Error("sin auditoría")
	}
	if s, err = orden(old, true); err != nil {
		t.Fatalf("volver: %v\n%s", err, s)
	}
	if name, id := fila(); name != old || id != viejo.ProjectID {
		t.Errorf("al volver: %s %s", name, id)
	}

	// La historia se subió a otro proyecto privado de la organización: se intercambian, y al revés vuelve.
	exec(`INSERT INTO projects (org_id, slug, name, jigd_project, visibility, jigd_project_id, jigd_created_ms)
		SELECT id, 'demo-subida', 'Subida', 'demo-nuevo', 'private', $1, $2 FROM organizations WHERE slug = 'casa'`, nuevo.ProjectID, nuevo.CreatedUnixMs)
	otra := func() (name, id string) {
		t.Helper()
		if err := pool.QueryRow(ctx, `SELECT jigd_project, COALESCE(jigd_project_id, '') FROM projects WHERE slug = 'demo-subida'`).Scan(&name, &id); err != nil {
			t.Fatal(err)
		}
		return name, id
	}
	if s, err = orden("demo-nuevo", false); err != nil || !strings.Contains(s, "se intercambian") {
		t.Fatalf("ensayo del intercambio: %v\n%s", err, s)
	}
	if name, _ := fila(); name != old {
		t.Errorf("el ensayo del intercambio cambió: %s", name)
	}
	if s, err = orden("demo-nuevo", true); err != nil {
		t.Fatalf("intercambio: %v\n%s", err, s)
	}
	name, id := fila()
	oname, oid := otra()
	if name != "demo-nuevo" || id != nuevo.ProjectID || oname != old || oid != viejo.ProjectID {
		t.Errorf("intercambio: %s %s / %s %s", name, id, oname, oid)
	}
	if s, err = orden(old, true); err != nil {
		t.Fatalf("deshacer el intercambio: %v\n%s", err, s)
	}
	name, _ = fila()
	if oname, _ = otra(); name != old || oname != "demo-nuevo" {
		t.Errorf("al deshacer: %s / %s", name, oname)
	}
}

// salidaVigilada llama a ver en cuanto se escribe el aviso, antes de que la orden siga.
type salidaVigilada struct {
	strings.Builder
	ver func()
}

func (s *salidaVigilada) Write(p []byte) (int, error) {
	if strings.Contains(string(p), "ATENCIÓN") {
		s.ver()
	}
	return s.Builder.Write(p)
}

// Un proyecto público que pasa a un proyecto de jig con contenido lo dice antes de cambiar nada, en el ensayo y al confirmar, y
// deja en cola el repaso entero de claves. Privado, o con el destino vacío, ni lo uno ni lo otro.
func TestAdminProyectoMotorAvisaDeLoQueQuedaPublico(t *testing.T) {
	pool := dbtest.Pool(t)
	jd := jigdtest.Start(t)
	old := jd.NewProject(map[string]string{"README.md": "# viejo\n"})
	lleno := jd.NewProject(map[string]string{"README.md": "# subido\n"})
	c := jigd.New(jd.Socket)
	ctx := context.Background()
	if _, err := c.ProjectCreate(ctx, "hueco", nil, "", ""); err != nil {
		t.Fatal(err)
	}
	viejo, err := c.ProjectInfo(ctx, old)
	if err != nil {
		t.Fatal(err)
	}
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO organizations (slug, name) VALUES ('casa', 'Casa')`)
	exec(`INSERT INTO projects (org_id, slug, name, jigd_project, visibility, jigd_project_id, jigd_created_ms)
		SELECT id, 'demo', 'Demo', $1, 'public', $2, $3 FROM organizations WHERE slug = 'casa'`, old, viejo.ProjectID, viejo.CreatedUnixMs)

	fila := func() (name string) {
		t.Helper()
		if err := pool.QueryRow(ctx, `SELECT jigd_project FROM projects WHERE slug = 'demo'`).Scan(&name); err != nil {
			t.Fatal(err)
		}
		return name
	}
	repasos := func() (n int) {
		t.Helper()
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM river_job WHERE kind = 'scan_secrets' AND args->>'all' = 'true'
			AND args->>'project_id' = (SELECT id::text FROM projects WHERE slug = 'demo')`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	var alAvisar []string // el proyecto de jig que tenía la fila en cada aviso
	orden := func(name string, confirm bool) string {
		t.Helper()
		out := &salidaVigilada{ver: func() { alAvisar = append(alAvisar, fila()) }}
		if err := cambiarMotor(ctx, pool, c, web.JigdSink(c), "casa", "demo", name, confirm, out); err != nil {
			t.Fatalf("%s (confirmar %v): %v\n%s", name, confirm, err, out.String())
		}
		return out.String()
	}
	callada := func(caso, name string, confirm bool) {
		t.Helper()
		if s := orden(name, confirm); strings.Contains(s, "ATENCIÓN") || repasos() != 0 {
			t.Errorf("%s: avisó o encoló (%d)\n%s", caso, repasos(), s)
		}
	}

	callada("público, ensayo con destino que no existe", "por-crear", false)
	callada("público, ensayo con destino vacío", "hueco", false)
	callada("público, destino vacío", "hueco", true)

	exec(`UPDATE projects SET visibility = 'private'`)
	callada("privado, ensayo", lleno, false)
	callada("privado", lleno, true)

	exec(`UPDATE projects SET visibility = 'public'`)
	s := orden(old, false)
	if !strings.HasPrefix(s, "ATENCIÓN: casa/demo es público") || !strings.Contains(s, "SIN QUE NADIE LA HAYA REVISADO") {
		t.Errorf("ensayo sin aviso:\n%s", s)
	}
	if fila() != lleno || repasos() != 0 {
		t.Errorf("el ensayo cambió algo: %s, %d repasos", fila(), repasos())
	}
	s = orden(old, true)
	if !strings.HasPrefix(s, "ATENCIÓN") || !strings.Contains(s, "en cola") || strings.Contains(s, "Aviso:") {
		t.Errorf("confirmación:\n%s", s)
	}
	if len(alAvisar) != 2 || alAvisar[1] != lleno {
		t.Errorf("el aviso tiene que salir antes de cambiar: %v", alAvisar)
	}
	if fila() != old || repasos() != 1 {
		t.Errorf("tras confirmar: %s, %d repasos", fila(), repasos())
	}
}

// La guarda de jighub_jig_para_siempre, con un UPDATE que apunta a todas las filas: sin «jighub.reemplazo_motor» ninguna
// huella cambia; con él, solo la de la fila nombrada.
func TestLaHuellaSoloCambiaEnLaFilaNombrada(t *testing.T) {
	pool := dbtest.Pool(t)
	ctx := context.Background()
	exec := func(sql string) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO organizations (slug, name) VALUES ('casa', 'Casa')`)
	exec(`INSERT INTO projects (org_id, slug, name, jigd_project, visibility, jigd_project_id, jigd_created_ms)
		SELECT o.id, s, s, 'casa.' || s, 'private', 'huella-' || s, 1000
		FROM organizations o, unnest(ARRAY['uno', 'dos']) s WHERE o.slug = 'casa'`)

	cambiarTodas := func(nombrada string) {
		t.Helper()
		tx, err := pool.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = tx.Rollback(ctx) }()
		if nombrada != "" {
			if _, err := tx.Exec(ctx, `SELECT set_config('jighub.reemplazo_motor', id::text, true) FROM projects WHERE slug = $1`, nombrada); err != nil {
				t.Fatal(err)
			}
		}
		tag, err := tx.Exec(ctx, `UPDATE projects SET jigd_project_id = 'otra-' || slug, jigd_created_ms = 2000`)
		if err != nil {
			t.Fatal(err)
		}
		if tag.RowsAffected() != 2 {
			t.Fatalf("el UPDATE alcanzó %d filas, no 2", tag.RowsAffected())
		}
		if err := tx.Commit(ctx); err != nil {
			t.Fatal(err)
		}
	}
	huella := func(slug, id string, ms int64) {
		t.Helper()
		var hayID string
		var hayMs int64
		if err := pool.QueryRow(ctx, `SELECT jigd_project_id, jigd_created_ms FROM projects WHERE slug = $1`, slug).Scan(&hayID, &hayMs); err != nil {
			t.Fatal(err)
		}
		if hayID != id || hayMs != ms {
			t.Errorf("%s: huella %s/%d, esperaba %s/%d", slug, hayID, hayMs, id, ms)
		}
	}

	cambiarTodas("")
	huella("uno", "huella-uno", 1000)
	huella("dos", "huella-dos", 1000)

	cambiarTodas("uno")
	huella("uno", "otra-uno", 2000)
	huella("dos", "huella-dos", 1000)

	// El ajuste era de aquella transacción: después vuelve a no cambiar nada.
	cambiarTodas("")
	huella("uno", "otra-uno", 2000)
	huella("dos", "huella-dos", 1000)
}
