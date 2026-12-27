package dbtest_test

import (
	"context"
	"fmt"
	"testing"

	"jighub/internal/dbtest"
)

// Cada prueba deja sin limpiar filas, secuencias, ajustes de sesión, avisos y cerrojos en una conexión que no suelta, y
// ninguna de las siguientes ve nada de eso, le toque una copia nueva o una usada y en cualquier orden.
func TestPoolEmpiezaLimpio(t *testing.T) {
	for i := range 4 {
		t.Run(fmt.Sprint(i), func(t *testing.T) {
			ctx := context.Background()
			pool := dbtest.Pool(t)
			conn, err := pool.Acquire(ctx)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(conn.Release) // corre antes que la limpieza de Pool: la conexión vuelve al pool con todo puesto
			var sucio string
			if err := conn.QueryRow(ctx, `SELECT concat_ws(' ',
				nullif((SELECT count(*) FROM users), 0), nullif((SELECT count(*) FROM audit_events), 0),
				CASE WHEN current_setting('work_mem') = '7MB' THEN 'work_mem' END,
				(SELECT string_agg(c, ',') FROM pg_listening_channels() c),
				nullif((SELECT count(*) FROM pg_locks WHERE locktype = 'advisory'
					AND database = (SELECT oid FROM pg_database WHERE datname = current_database())), 0))`).Scan(&sucio); err != nil {
				t.Fatal(err)
			}
			var primero int64
			if err := conn.QueryRow(ctx, "INSERT INTO audit_events (action) VALUES ('x') RETURNING id").Scan(&primero); err != nil {
				t.Fatal(err)
			}
			if sucio != "" || primero != 1 {
				t.Fatalf("heredó %q, y su primer número fue %d", sucio, primero)
			}
			for _, q := range []string{
				"INSERT INTO users (handle, display_name) VALUES ('ana', 'Ana')",
				"SET work_mem = '7MB'",
				"LISTEN sobra",
				"SELECT pg_advisory_lock(7)",
			} {
				if _, err := conn.Exec(ctx, q); err != nil {
					t.Fatalf("%s: %v", q, err)
				}
			}
		})
	}
}
