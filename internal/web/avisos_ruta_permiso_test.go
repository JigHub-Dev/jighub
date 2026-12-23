package web_test

import (
	"context"
	"net/http"
	"net/url"
	"testing"

	"jighub/internal/pathwatch"
	"jighub/internal/store"
)

// Quien no puede leer el proyecto no sigue sus rutas, y quien dejó de poder no recibe el aviso.
func TestAvisosDeRutaSinPermisoDeLectura(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	owner := e.cookie
	ctx := context.Background()
	e.sql(t, `UPDATE projects SET visibility = 'private' WHERE slug = 'jig'`)
	eva, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "eva", DisplayName: "Eva"})
	if err != nil {
		t.Fatal(err)
	}
	e.sessionFor(t, eva.ID)
	if w := e.post(t, "/equipo/jig/avisos-de-ruta", url.Values{"ruta": {"src"}}, nil); w.Code == http.StatusSeeOther {
		t.Fatal("sigue una ruta de un proyecto que no puede leer")
	}
	const p = `(SELECT id FROM projects WHERE slug = 'jig')`
	// Como si la siguiera desde cuando sí podía.
	e.sql(t, `INSERT INTO path_watches (project_id, user_id, path, tx) VALUES (`+p+`, $1, 'src', 1000)`, eva.ID)
	e.sql(t, `INSERT INTO trunk_index (project_id, tx, parent, kind, agent, motive, task, folder, files, has_notes, landed_at)
		VALUES (`+p+`, 1001, 1000, 'land', 'robot', 'm', 't', 'f', 1, false, now())`)
	e.sql(t, `INSERT INTO path_touch (project_id, path, tx, op, size) VALUES (`+p+`, 'src/a.go', 1001, 'add', 1)`)
	e.sql(t, `INSERT INTO trunk_index_state (project_id, indexed_tip, touch_tip) VALUES (`+p+`, 1001, 1001)
		ON CONFLICT (project_id) DO UPDATE SET indexed_tip = 1001, touch_tip = 1001`)
	if err := pathwatch.New(e.pool(t), e.q).Sweep(ctx); err != nil {
		t.Fatal(err)
	}
	if n := e.cuenta(t, `SELECT count(*) FROM notifications WHERE kind = 'ruta-cambiada' AND user_id = $1`, eva.ID); n != 0 {
		t.Errorf("avisos a quien no puede leer: %d", n)
	}
	e.cookie = owner
}
