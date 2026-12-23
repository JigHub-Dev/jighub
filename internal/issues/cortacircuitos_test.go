package issues_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/jigd"
	"jighub/internal/store"
)

// recorded apunta en el índice un registro del tronco de ahora; of 0 es un land.
func (e env) recorded(t *testing.T, tx, of int64, agent string) {
	t.Helper()
	p := store.UpsertTrunkRecordParams{ProjectID: e.proj.ID, Tx: tx, Parent: tx - 1, Kind: "land", Agent: agent, Motive: "cambio", Folder: "f",
		LandedAt: pgtype.Timestamptz{Time: time.Now(), Valid: true}}
	if of != 0 {
		p.Kind, p.OfTx = "revert", &of
	}
	if err := e.q.UpsertTrunkRecord(context.Background(), p); err != nil {
		t.Fatal(err)
	}
}

func (e env) robot() issues.Taker {
	id := e.bot.ID
	return issues.Taker{Actor: conv.Actor{Kind: "agent", UserID: &id, Name: "robot"}, Owner: e.ana.ID, Agent: "robot", Assignee: &id}
}

func (e env) cutOff(t *testing.T) bool {
	t.Helper()
	_, err := e.svc.Take(context.Background(), e.cp, e.robot())
	var stopped *issues.BreakerStopped
	if errors.As(err, &stopped) {
		return true
	}
	// Con su tope de tomados lleno el cortacircuitos ya lo dejó pasar.
	if err != nil && !errors.Is(err, issues.ErrQueueLimit) {
		t.Fatal(err)
	}
	return false
}

func (e env) breaker(t *testing.T, reverts int) {
	t.Helper()
	if err := e.svc.SetBreaker(context.Background(), e.cp, e.ana.ID, issues.Breaker{Reverts: reverts, Hours: 8}); err != nil {
		t.Fatal(err)
	}
}

func TestBreakerStopsNewTasksUntilAPersonLiftsIt(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	e.queued(t, 8)
	held, err := e.svc.Take(ctx, e.cp, e.robot())
	if err != nil || held == nil {
		t.Fatalf("tomar: %v %v", held, err)
	}
	e.recorded(t, 1, 0, "robot")
	e.recorded(t, 2, 0, "robot")
	e.recorded(t, 3, 0, "robot")
	e.recorded(t, 4, 1, "ana")
	e.recorded(t, 5, 2, "ana")
	if e.cutOff(t) {
		t.Fatal("de fábrica está apagado")
	}
	e.breaker(t, 3)
	// No cuentan: lo que revierte otro agente (aunque sea para quitarse competencia), lo que revierte él mismo ni una
	// reversión que alguien deshizo.
	e.recorded(t, 6, 3, "otro-agente")
	e.recorded(t, 7, 3, "robot")
	e.recorded(t, 8, 0, "robot")
	e.recorded(t, 9, 8, "ana")
	e.recorded(t, 10, 9, "ana")
	if e.cutOff(t) {
		t.Fatal("solo hay dos reversiones que cuenten")
	}
	e.recorded(t, 11, 3, "ana")
	if !e.cutOff(t) || !e.cutOff(t) {
		t.Fatal("con tres no debía recibir tarea, ni al insistir")
	}
	if _, err := e.svc.RenewTaken(ctx, e.cp, held.Issue.Number, e.robot()); err != nil {
		t.Fatalf("lo tomado sigue siendo suyo: %v", err)
	}
	stops, err := e.svc.BreakerStops(ctx, e.cp)
	if err != nil || len(stops) != 1 || stops[0].Agent != "robot" || len(stops[0].Txs) != 3 {
		t.Fatalf("frenados: %+v %v", stops, err)
	}
	var notices int
	if err := e.pool.QueryRow(ctx, "SELECT count(*) FROM notifications WHERE user_id = $1 AND subject = 'cortacircuitos'", e.ana.ID).Scan(&notices); err != nil || notices != 1 {
		t.Fatalf("avisos: %d %v", notices, err)
	}
	if changed, err := e.svc.LiftBreaker(ctx, e.cp, "@robot", e.ana.ID); err != nil || !changed {
		t.Fatalf("habilitar: %v %v", changed, err)
	}
	if e.cutOff(t) {
		t.Fatal("lo revertido antes de habilitarlo no vuelve a contar")
	}
}

// verdicts contesta a Show como jig: by son los @N que revirtió el verificador.
type verdicts struct {
	by   map[uint64]bool
	down bool
}

func (v *verdicts) Show(_ context.Context, _ string, tx uint64) (jigd.Show, error) {
	if v.down {
		return jigd.Show{}, errors.New("jig no contesta")
	}
	out := jigd.Show{Record: jigd.Record{Tx: tx, Kind: jigd.Kind{Type: "revert"}, TimeUnixMs: 5}}
	if v.by[tx] {
		out.Report = &jigd.RevertReport{Revert: tx, TimeMs: 5}
	}
	return out, nil
}

func (v *verdicts) Approval(context.Context, string, string) (jigd.Approval, error) {
	return jigd.Approval{}, errors.New("sin uso")
}

func (v *verdicts) DiffStat(context.Context, string, uint64) (jigd.Diff, error) {
	return jigd.Diff{}, errors.New("sin uso")
}

func TestBreakerCountsTheVerifierOnlyWithItsReport(t *testing.T) {
	e := setup(t)
	e.queued(t, 4)
	jig := &verdicts{by: map[uint64]bool{}, down: true}
	e.svc.Jig = jig
	e.breaker(t, 1)
	e.recorded(t, 1, 0, "robot")
	e.recorded(t, 2, 1, "jigd")
	if e.cutOff(t) {
		t.Fatal("sin poder confirmarlo no se frena a nadie")
	}
	jig.down = false
	if e.cutOff(t) {
		t.Fatal("firmar como «jigd» no basta")
	}
	jig.by[2] = true
	if !e.cutOff(t) {
		t.Fatal("la reversión del verificador cuenta")
	}
	// Apagarlo habilita a todos.
	e.breaker(t, 0)
	if e.cutOff(t) {
		t.Fatal("apagado no frena")
	}
}
