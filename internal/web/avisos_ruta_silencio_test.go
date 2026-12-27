package web_test

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/pathwatch"
	"jighub/internal/store"
)

// Una ruta se sigue a mano: con el proyecto en silencio el aviso se guarda y no sale por correo ni por la bandeja (internal/callado).
func TestAvisosDeRutaConElProyectoEnSilencio(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	ctx := context.Background()
	e.sql(t, `UPDATE projects SET visibility = 'public' WHERE slug = 'jig'`)
	luis, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "luis", DisplayName: "Luis"})
	if err != nil {
		t.Fatal(err)
	}
	const p = `(SELECT id FROM projects WHERE slug = 'jig')`
	e.sql(t, `UPDATE users SET email = 'luis@example.com' WHERE id = $1`, luis.ID)
	e.sql(t, `INSERT INTO notification_prefs (user_id, email_immediate) VALUES ($1, true)`, luis.ID)
	e.sql(t, `INSERT INTO project_subscriptions (user_id, project_id, level) VALUES ($1, `+p+`, 'silencio')`, luis.ID)

	// Una carpeta y un tramo seguidos, cada uno con un cambio de un agente. El tramo ya perdido avisa sin leer contenidos.
	e.sql(t, `INSERT INTO path_watches (project_id, user_id, path, tx) VALUES (`+p+`, $1, 'src', 1000)`, luis.ID)
	e.sql(t, `INSERT INTO code_watches (project_id, user_id, path, symbol, scope, from_line, to_line, tx, lost)
		VALUES (`+p+`, $1, 'doc/a.txt', '', '', 1, 2, 1000, true)`, luis.ID)
	for tx, path := range map[string]string{"1001": "src/a.go", "1002": "doc/a.txt"} {
		e.sql(t, `INSERT INTO trunk_index (project_id, tx, parent, kind, agent, motive, task, folder, files, has_notes, landed_at)
			VALUES (`+p+`, `+tx+`, `+tx+` - 1, 'land', 'robot', 'm', 't', 'f', 1, false, now())`)
		e.sql(t, `INSERT INTO path_touch (project_id, path, tx, op, size) VALUES (`+p+`, $1, `+tx+`, 'add', 1)`, path)
	}
	e.sql(t, `INSERT INTO trunk_index_state (project_id, indexed_tip, touch_tip) VALUES (`+p+`, 1002, 1002)
		ON CONFLICT (project_id) DO UPDATE SET indexed_tip = 1002, touch_tip = 1002`)
	if err := pathwatch.New(e.pool(t), e.q).Sweep(ctx); err != nil {
		t.Fatal(err)
	}
	if err := pathwatch.NewCode(e.pool(t), e.q, nil).Sweep(ctx); err != nil {
		t.Fatal(err)
	}

	if n := e.cuenta(t, `SELECT count(*) FROM notifications WHERE kind = 'ruta-cambiada' AND user_id = $1`, luis.ID); n != 2 {
		t.Fatalf("guardados en silencio: %d avisos, se esperaban 2", n)
	}
	mail := func() (n int) {
		t.Helper()
		rows, err := e.q.ListPendingEmail(ctx, store.ListPendingEmailParams{Ahora: pgtype.Timestamptz{Time: time.Now(), Valid: true}, MaxFilas: 100})
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range rows {
			if r.UserID == luis.ID && r.Kind == "ruta-cambiada" {
				n++
			}
		}
		return n
	}
	if n := mail(); n != 0 {
		t.Fatalf("correo en silencio: %d", n)
	}
	// Sin el silencio sí salen: la comprobación de arriba sabe fallar.
	e.sql(t, `DELETE FROM project_subscriptions WHERE user_id = $1`, luis.ID)
	if n := mail(); n != 2 {
		t.Fatalf("correo sin silencio: %d, se esperaban 2", n)
	}
}
