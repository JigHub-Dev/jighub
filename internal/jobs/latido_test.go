package jobs

import (
	"context"
	"testing"
	"time"

	"jighub/internal/dbtest"
)

func TestRescataTrabajosSinLatido(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.Pool(t)
	add := func(kind, latido string) int64 {
		var id int64
		err := pool.QueryRow(ctx, `INSERT INTO river_job (kind, state, attempt, max_attempts, attempted_at, args, metadata, queue, priority)
VALUES ($1, 'running', 1, 1, now() - interval '10 minutes', '{}', $2::jsonb, 'default', 1) RETURNING id`, kind, latido).Scan(&id)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	vivo := add(MigrateArgs{}.Kind(), `{"latido": 9999999999}`)
	mudo := add(MigrateArgs{}.Kind(), `{"latido": 1}`)
	sinLatido := add(PushMirrorArgs{}.Kind(), `{}`)
	ajeno := add("refresh_all", `{}`)
	copia := add("copy_project", `{"latido": 1}`)
	// Recién vuelto de una espera: el latido es del intento anterior, pero acaba de arrancar.
	aplazado := add("copy_project", `{"latido": 1}`)
	if _, err := pool.Exec(ctx, `UPDATE river_job SET attempted_at = now() WHERE id = $1`, aplazado); err != nil {
		t.Fatal(err)
	}

	n, err := rescueSilent(ctx, pool, 3*time.Minute)
	if err != nil || n != 3 {
		t.Fatalf("rescatados = %d, %v; quería 3", n, err)
	}
	for id, want := range map[int64]string{vivo: "running", mudo: "retryable", sinLatido: "retryable", ajeno: "running", copia: "retryable", aplazado: "running"} {
		var state string
		if err := pool.QueryRow(ctx, `SELECT state FROM river_job WHERE id = $1`, id).Scan(&state); err != nil || state != want {
			t.Errorf("trabajo %d = %q, %v; quería %q", id, state, err, want)
		}
	}
}
