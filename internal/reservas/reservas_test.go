package reservas_test

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	"jighub/internal/dbtest"
	"jighub/internal/quota"
	"jighub/internal/reservas"
	"jighub/internal/store"
)

// Quien consume una reserva trae el cerrojo de la organización y va después a la fila: apartar un nombre toma los dos en el
// mismo orden, así que mientras espera a la organización no tiene ninguna fila de reserva tomada.
func TestApartarEsperaALaOrganizacionSinReservasTomadas(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.Pool(t)
	org, err := store.New(pool).CreateOrg(ctx, store.CreateOrgParams{Slug: "acme", Name: "Acme"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, "INSERT INTO project_reservations (org_id, slug, jigd_project, expires_at) VALUES ($1, 'web', 'web', now() - interval '1 hour')", org.ID); err != nil {
		t.Fatal(err)
	}
	hold, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = hold.Rollback(ctx) }()
	var pid int32
	if err := hold.QueryRow(ctx, "SELECT pg_backend_pid() FROM organizations WHERE id = $1 FOR NO KEY UPDATE", org.ID).Scan(&pid); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := reservas.Take(ctx, pool, quota.New(pool, true), reservas.Request{Org: org.ID, Slug: "web", JigdProject: "web"})
		done <- err
	}()
	for deadline := time.Now().Add(15 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		var waiting bool
		if err := pool.QueryRow(ctx, "SELECT EXISTS (SELECT FROM pg_stat_activity WHERE $1::int = ANY(pg_blocking_pids(pid)))", pid).Scan(&waiting); err != nil {
			t.Fatal(err)
		}
		if waiting {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("apartar no llegó a esperar a la organización")
		}
	}
	if _, err := hold.Exec(ctx, "SELECT 1 FROM project_reservations WHERE org_id = $1 FOR UPDATE NOWAIT", org.ID); err != nil {
		t.Fatalf("apartar tiene la fila de la reserva tomada mientras espera a la organización: %v", err)
	}
	if err := hold.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

// Soltar no pierde la marca de un intento a medias: ni la propia ni la de otro origen que la reserva sustituyó.
func TestSoltarConservaLaMarcaDeUnIntentoAMedias(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.Pool(t)
	q := store.New(pool)
	org, err := q.CreateOrg(ctx, store.CreateOrgParams{Slug: "acme", Name: "Acme"})
	if err != nil {
		t.Fatal(err)
	}
	from, err := q.CreateProject(ctx, store.CreateProjectParams{OrgID: org.ID, Slug: "base", Name: "Base", JigdProject: "base", Visibility: "private"})
	if err != nil {
		t.Fatal(err)
	}
	quotas := quota.New(pool, true)
	take := func(origin *uuid.UUID) reservas.Reservation {
		t.Helper()
		res, err := reservas.Take(ctx, pool, quotas, reservas.Request{Org: org.ID, Slug: "web", JigdProject: "web", Origin: origin})
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	reservas.Abandon(ctx, pool, take(&from.ID)) // derivar sin respuesta de jig
	reservas.Release(ctx, pool, take(nil))      // otro intento con el mismo nombre, rechazado
	again := take(&from.ID)
	if !again.Orphan {
		t.Fatal("la negativa a otro origen borró la marca")
	}
	reservas.Release(ctx, pool, again) // el reintento tampoco llegó a jig
	if !take(&from.ID).Orphan {
		t.Fatal("soltar el reintento borró la marca")
	}
}
