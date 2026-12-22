package db_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"
	"github.com/riverqueue/river/rivermigrate"

	"jighub/internal/db"
	"jighub/internal/dbtest"
)

// Dos procesos que arrancan a la vez no se pisan migrando.
func TestMigrarALaVez(t *testing.T) {
	pool := dbtest.Pool(t)
	ctx := context.Background()
	simularPendiente(t, pool)
	var wg sync.WaitGroup
	errs := make(chan error, 3)
	for range 3 {
		wg.Go(func() { errs <- db.Migrate(ctx, pool) })
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
}

// Con otra versión atendiendo, una migración incompatible no se aplica; parada, sí.
func TestMigracionIncompatible(t *testing.T) {
	pool := dbtest.Pool(t)
	ctx := context.Background()
	p, err := db.MigracionesPendientes(ctx, pool)
	if err != nil || len(p.Goose)+len(p.River) != 0 || p.BaseVacia || p.RequiereCorte() {
		t.Fatalf("recién migrada: %+v %v", p, err)
	}
	simularPendiente(t, pool)
	p, err = db.MigracionesPendientes(ctx, pool)
	if err != nil || len(p.Goose) != 1 || !p.RequiereCorte() {
		t.Fatalf("con un DROP TABLE pendiente: %+v %v", p, err)
	}

	vieja, parar := context.WithCancel(ctx)
	if err := db.EnMarcha(vieja, pool); err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(ctx, pool); !errors.Is(err, db.ErrRequiereCorte) {
		t.Fatalf("con la anterior atendiendo: %v", err)
	}
	parar()
	esperar(t, func() bool { return db.Migrate(ctx, pool) == nil })
}

func esperar(t *testing.T, ok func() bool) {
	t.Helper()
	for limite := time.Now().Add(10 * time.Second); !ok(); time.Sleep(50 * time.Millisecond) {
		if time.Now().After(limite) {
			t.Fatal("no llegó a tiempo")
		}
	}
}

// simularPendiente deja sin aplicar 20261231260000_sin_lapidas (borra una tabla).
func simularPendiente(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	for _, q := range []string{"DELETE FROM goose_db_version WHERE version_id = 20261231260000", "CREATE TABLE project_tombstones (x int)"} {
		if _, err := pool.Exec(context.Background(), q); err != nil {
			t.Fatal(err)
		}
	}
}

// Al actualizar River, mira sus migraciones nuevas antes de subir riverRevisada (internal/db/migrar.go).
func TestRiverRevisada(t *testing.T) {
	pool := dbtest.Pool(t)
	m, err := rivermigrate.New(riverpgxv5.New(pool), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range m.AllVersions() {
		if v.Version > db.RiverRevisada {
			t.Errorf("River trae la migración %d sin revisar (revisadas hasta %d)", v.Version, db.RiverRevisada)
		}
	}
}

// La versión anterior arranca (también en modo cloud) contra una base que la nueva ya migró y añadió una tabla: es lo que hace
// falta para volver atrás o reiniciarla a mitad de una actualización. Sin migración posterior a la vista, sigue sin arrancar.
func TestArrancaContraUnaBaseAdelantada(t *testing.T) {
	admin := dbtest.Pool(t)
	ctx := context.Background()
	// Una global y una de organización, aislada como lo hacen las migraciones.
	for _, q := range []string{"CREATE TABLE futura (id int)", "CREATE TABLE futura_org (id int)",
		"SELECT jighub_rls_aplicar('futura_org', NULL, NULL, 'estricta')"} {
		if _, err := admin.Exec(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	app := dbtest.CloudPool(t, admin)
	if err := db.VerifyCloud(ctx, app); err == nil {
		t.Fatal("con la base al día, una tabla sin clasificar no debe dejar arrancar")
	}
	if _, err := admin.Exec(ctx, `INSERT INTO goose_db_version (version_id, is_applied) VALUES (99990101000000, true)`); err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(ctx, app); err != nil {
		t.Fatalf("migrando contra una base adelantada: %v", err)
	}
	if err := db.VerifyCloud(ctx, app); err != nil {
		t.Fatalf("la versión anterior debe arrancar: %v", err)
	}
}
