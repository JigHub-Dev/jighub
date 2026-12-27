package db_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"
	"github.com/riverqueue/river/rivermigrate"

	"jighub/internal/db"
	"jighub/internal/dbtest"
)

// Con una transacción larga sobre la tabla que se va a migrar, las escrituras de la versión en marcha no esperan más de 2 s,
// y la migración entra cuando la transacción se suelta.
func TestMigrarNoFrenaALasEscrituras(t *testing.T) {
	ejecutar := func(t *testing.T, pool *pgxpool.Pool, q string) {
		t.Helper()
		if _, err := pool.Exec(context.Background(), q); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []struct {
		nombre    string
		preparar  func(*testing.T, *pgxpool.Pool)
		escritura string // también es lo que deja abierto la transacción larga
		hecho     string
	}{
		{"migración de jighub", func(t *testing.T, pool *pgxpool.Pool) {
			ejecutar(t, pool, "ALTER TABLE issue_scan_state DROP COLUMN unread")
			ejecutar(t, pool, "DELETE FROM goose_db_version WHERE version_id = 20261251000110")
		}, "UPDATE issue_scan_state SET project_id = project_id WHERE false",
			"SELECT EXISTS (SELECT FROM pg_attribute WHERE attrelid = 'issue_scan_state'::regclass AND attname = 'unread' AND NOT attisdropped)"},
		{"migración de la cola", func(t *testing.T, pool *pgxpool.Pool) {
			m, err := rivermigrate.New(riverpgxv5.New(pool), nil)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := m.Migrate(context.Background(), rivermigrate.DirectionDown, &rivermigrate.MigrateOpts{TargetVersion: 6}); err != nil {
				t.Fatal(err)
			}
		}, "UPDATE river_job SET attempt = attempt WHERE false",
			"SELECT max(version) >= 7 FROM river_migration WHERE line = 'main'"},
		{"disparadores de la cola", func(t *testing.T, pool *pgxpool.Pool) {
			ejecutar(t, pool, "COMMENT ON FUNCTION jighub_tocar_cola() IS 'de antes'")
		}, "UPDATE river_job SET attempt = attempt WHERE false",
			"SELECT obj_description(to_regproc('jighub_tocar_cola'), 'pg_proc') <> 'de antes'"},
	} {
		t.Run(c.nombre, func(t *testing.T) {
			pool := dbtest.Pool(t)
			ctx := context.Background()
			c.preparar(t, pool)
			larga, err := pool.Begin(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer larga.Rollback(ctx)
			if _, err := larga.Exec(ctx, c.escritura); err != nil {
				t.Fatal(err)
			}

			fin := make(chan error, 1)
			empezo := time.Now()
			go func() { fin <- db.Migrate(ctx, pool) }()
			// Más de un intento, también de los de 5 s: la transacción sigue abierta.
			var peor time.Duration
			for time.Since(empezo) < 7*time.Second {
				// Con plazo: si la migración esperase sin tope, la escritura no volvería hasta soltar la transacción.
				con, cancelar := context.WithTimeout(ctx, 8*time.Second)
				antes := time.Now()
				_, err := pool.Exec(con, c.escritura)
				peor = max(peor, time.Since(antes))
				cancelar()
				if errors.Is(err, context.DeadlineExceeded) {
					break
				}
				if err != nil {
					t.Fatal(err)
				}
				time.Sleep(20 * time.Millisecond)
			}
			select {
			case err := <-fin:
				t.Fatalf("con la tabla retenida no tenía que haber terminado: %v", err)
			default:
			}
			soltada := time.Now()
			if err := larga.Commit(ctx); err != nil {
				t.Fatal(err)
			}
			select {
			case err := <-fin:
				if err != nil {
					t.Fatal(err)
				}
			case <-time.After(10 * time.Second):
				t.Fatal("la migración no entró al soltar la tabla")
			}
			t.Logf("peor escritura %v; la migración entró %v después de soltar", peor, time.Since(soltada))
			if peor > 2*time.Second {
				t.Errorf("una escritura esperó %v", peor)
			}
			var hecho bool
			if err := pool.QueryRow(ctx, c.hecho).Scan(&hecho); err != nil || !hecho {
				t.Fatalf("la migración no quedó aplicada: %v %v", hecho, err)
			}
		})
	}
}
