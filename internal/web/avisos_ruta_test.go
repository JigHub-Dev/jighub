package web_test

import (
	"context"
	"net/http"
	"net/url"
	"testing"

	"jighub/internal/pathwatch"
	"jighub/internal/store"
)

func TestAvisosDeRuta(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	owner := e.cookie
	ctx := context.Background()
	e.sql(t, `UPDATE projects SET visibility = 'public' WHERE slug = 'jig'`)
	luis, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "luis", DisplayName: "Luis"})
	if err != nil {
		t.Fatal(err)
	}
	const page = "/equipo/jig/avisos-de-ruta"

	e.cookie = nil
	if w := e.get(t, page); w.Code == http.StatusOK {
		t.Errorf("sin sesión se ve la lista")
	}
	e.sessionFor(t, luis.ID)
	if w := e.post(t, page, url.Values{"ruta": {"../x"}}, nil); w.Code != http.StatusUnprocessableEntity {
		t.Errorf("ruta que no vale: %d", w.Code)
	}
	if w := e.post(t, page, url.Values{"ruta": {"/src/"}}, nil); w.Code != http.StatusSeeOther {
		t.Fatalf("seguir: %d %s", w.Code, body(w))
	}
	if n := e.cuenta(t, `SELECT count(*) FROM path_watches WHERE path = 'src'`); n != 1 {
		t.Fatalf("rutas: %d", n)
	}
	expect(t, e.get(t, page), 200, "Rutas que sigues", ">src</a>")

	// Entran dos cambios: uno de un agente dentro de la carpeta y otro que no la toca. Avisa solo por el primero.
	const p = `(SELECT id FROM projects WHERE slug = 'jig')`
	for tx, path := range map[string]string{"1001": "src/a.go", "1002": "srcx/b.go"} {
		e.sql(t, `INSERT INTO trunk_index (project_id, tx, parent, kind, agent, motive, task, folder, files, has_notes, landed_at)
			VALUES (`+p+`, `+tx+`, `+tx+` - 1, 'land', 'robot', 'm', 't', 'f', 1, false, now())`)
		e.sql(t, `INSERT INTO path_touch (project_id, path, tx, op, size) VALUES (`+p+`, $1, `+tx+`, 'add', 1)`, path)
	}
	// Un cambio que la propia persona firmó con su nombre de antes tampoco le avisa.
	e.sql(t, `INSERT INTO renamed_names (kind, slug, subject) VALUES ('user', 'luisa', $1)`, luis.ID)
	e.sql(t, `INSERT INTO trunk_index (project_id, tx, parent, kind, agent, human, motive, task, folder, files, has_notes, landed_at)
		VALUES (`+p+`, 1003, 1002, 'land', 'robot', 'luisa', 'm', 't', 'f', 1, false, now())`)
	e.sql(t, `INSERT INTO path_touch (project_id, path, tx, op, size) VALUES (`+p+`, 'src/c.go', 1003, 'add', 1)`)
	e.sql(t, `UPDATE path_watches SET tx = 1000`)
	e.sql(t, `INSERT INTO trunk_index_state (project_id, indexed_tip, touch_tip) VALUES (`+p+`, 1003, 1003)
		ON CONFLICT (project_id) DO UPDATE SET indexed_tip = 1003, touch_tip = 1003`)
	svc := pathwatch.New(e.pool(t), e.q)
	for range 2 { // la segunda pasada no repite
		if err := svc.Sweep(ctx); err != nil {
			t.Fatal(err)
		}
	}
	const notices = `SELECT coalesce(sum(count), 0) FROM notifications WHERE kind = 'ruta-cambiada' AND user_id = $1 AND href = '/equipo/jig/cambio/1001'`
	if n := e.cuenta(t, notices, luis.ID); n != 1 {
		t.Errorf("avisos a luis: %d", n)
	}

	if w := e.post(t, page, url.Values{"ruta": {"src"}, "accion": {"dejar"}}, nil); w.Code != http.StatusSeeOther {
		t.Fatalf("dejar: %d", w.Code)
	}
	if n := e.cuenta(t, `SELECT count(*) FROM path_watches`); n != 0 {
		t.Errorf("quedan %d", n)
	}
	e.cookie = owner
}
