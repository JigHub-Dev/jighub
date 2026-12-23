package deployments_test

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/deployments"
	"jighub/internal/store"
)

func TestVueltaAtrasAutomatica(t *testing.T) {
	e := setup(t)
	e.environment(t, deployments.EnvironmentInput{Name: "pruebas", Position: 1, AutoRollback: true})
	e.environment(t, deployments.EnvironmentInput{Name: "produccion", Position: 2})
	finish := func(env string, tx uint64, state string) {
		t.Helper()
		d := e.request(t, who(e.owner), env, tx)
		if _, err := e.svc.SetState(e.ctx, e.p, who(e.owner), d.ID, state, "", ""); err != nil {
			t.Fatal(err)
		}
	}
	rollbacks := func() (n int) {
		t.Helper()
		if err := e.pool.QueryRow(e.ctx, "SELECT count(*) FROM deployments WHERE rollback").Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}

	// Sin nada bueno antes, no hay a qué volver; y en el entorno que no la tiene puesta, nada.
	finish("pruebas", 2, deployments.StateFailed)
	finish("produccion", 2, deployments.StateOK)
	finish("produccion", 3, deployments.StateFailed)
	if n := rollbacks(); n != 0 {
		t.Fatalf("vueltas atrás que no tocaban: %d", n)
	}

	finish("pruebas", 3, deployments.StateOK)
	finish("pruebas", 4, deployments.StateFailed)
	var tx int64
	var state, by string
	if err := e.pool.QueryRow(e.ctx, "SELECT tx, state, requested_by FROM deployments WHERE rollback").Scan(&tx, &state, &by); err != nil {
		t.Fatal(err)
	}
	if tx != 3 || state != deployments.StateAuthorized || by != "jighub" {
		t.Fatalf("vuelta atrás a @%d, %s, de %s", tx, state, by)
	}

	// La vuelta atrás que falla no encadena otra.
	var id string
	if err := e.pool.QueryRow(e.ctx, "SELECT id::text FROM deployments WHERE rollback").Scan(&id); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(e.ctx, "UPDATE deployments SET state = 'fallido', finished_at = now() WHERE id = $1", id); err != nil {
		t.Fatal(err)
	}
	if n := rollbacks(); n != 1 {
		t.Fatalf("vueltas atrás: %d", n)
	}

	// Fallan los checks: el verificador revierte un cambio que lleva lo puesto y se vuelve al que no lo lleva, una sola vez.
	finish("pruebas", 5, deployments.StateOK)
	e.svc.ByVerifier = func(_ context.Context, _ store.Project, tx uint64) bool { return tx == 6 }
	of := int64(4)
	if err := e.q.UpsertTrunkRecord(e.ctx, store.UpsertTrunkRecordParams{ProjectID: e.p.ID, Tx: 6, Parent: 5, Kind: "revert", OfTx: &of, Agent: "jigd", Motive: "Revierte @4", Files: 1,
		LandedAt: pgtype.Timestamptz{Time: time.Now(), Valid: true}}); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := e.svc.AutoRollbacks(e.ctx); err != nil {
			t.Fatal(err)
		}
	}
	if n := rollbacks(); n != 2 {
		t.Fatalf("vueltas atrás tras revertir el verificador: %d", n)
	}
	if err := e.pool.QueryRow(e.ctx, "SELECT tx, state FROM deployments WHERE rollback AND state <> 'fallido'").Scan(&tx, &state); err != nil {
		t.Fatal(err)
	}
	if tx != 3 || state != deployments.StateAuthorized {
		t.Fatalf("tras revertir @4 se vuelve a @3: @%d %s", tx, state)
	}
}
