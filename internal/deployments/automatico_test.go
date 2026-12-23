package deployments_test

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/deployments"
	"jighub/internal/store"
)

func TestElEntornoPideSolo(t *testing.T) {
	e := setup(t)
	green := uint64(2)
	e.svc.Verified = func(context.Context, store.Project) (uint64, error) { return green, nil }
	e.environment(t, deployments.EnvironmentInput{Name: "pruebas", Position: 1, AutoRequest: deployments.AutoVerified})
	e.environment(t, deployments.EnvironmentInput{Name: "produccion", Position: 2, AutoRequest: deployments.AutoPrevious, NeedsApproval: true})
	history := func() []deployments.Deployment {
		t.Helper()
		if err := e.svc.AutoRequests(e.ctx); err != nil {
			t.Fatal(err)
		}
		list, _, err := e.svc.History(e.ctx, e.p, nil, nil, 50)
		if err != nil {
			t.Fatal(err)
		}
		return list
	}
	list := history()
	if len(list) != 1 || list[0].Environment != "pruebas" || list[0].Tx != 2 || list[0].State != deployments.StateAuthorized || list[0].Agent {
		t.Fatalf("primer verde: %+v", list)
	}
	if got := history(); len(got) != 1 {
		t.Fatalf("el mismo verde no se pide dos veces: %+v", got)
	}
	if _, err := e.svc.SetState(e.ctx, e.p, who(e.owner), list[0].ID, deployments.StateOK, "", ""); err != nil {
		t.Fatal(err)
	}
	list = history()
	if len(list) != 2 || list[0].Environment != "produccion" || list[0].State != deployments.StateRequested {
		t.Fatalf("sube al siguiente: %+v", list)
	}
	// Quien no lo pidió nadie lo puede aprobar cualquiera con permiso.
	if err := e.svc.MayApprove(e.ctx, e.p, who(e.owner), list[0]); err != nil {
		t.Errorf("aprobar lo pedido solo: %v", err)
	}
	_, _, err := e.svc.SaveEnvironment(e.ctx, e.p, who(e.owner), deployments.EnvironmentInput{Name: "malo", AutoRequest: "siempre"})
	wantKind(t, "origen que no existe", err, deployments.KindInvalid, "invalid")
}

// Lo pedido solo no lo aprueba quien escribió lo que entra ni quien responde del agente que lo escribió.
func TestPedidoSoloNoLoApruebaSuAutor(t *testing.T) {
	e := setup(t)
	pedro := e.user(t, "pedro", "maintainer")
	e.agent(t, "bot", pedro)
	land := func(tx int64, agent string) {
		t.Helper()
		if err := e.q.UpsertTrunkRecord(e.ctx, store.UpsertTrunkRecordParams{ProjectID: e.p.ID, Tx: tx, Parent: tx - 1, Kind: "land", Agent: agent, Motive: "cambio", Files: 1,
			LandedAt: pgtype.Timestamptz{Time: time.Now(), Valid: true}}); err != nil {
			t.Fatal(err)
		}
	}
	green := uint64(6)
	land(6, "bot")
	e.svc.Verified = func(context.Context, store.Project) (uint64, error) { return green, nil }
	e.environment(t, deployments.EnvironmentInput{Name: "produccion", AutoRequest: deployments.AutoVerified, NeedsApproval: true})
	last := func() deployments.Deployment {
		t.Helper()
		if err := e.svc.AutoRequests(e.ctx); err != nil {
			t.Fatal(err)
		}
		list, _, err := e.svc.History(e.ctx, e.p, nil, nil, 1)
		if err != nil || len(list) != 1 {
			t.Fatal(list, err)
		}
		return list[0]
	}
	d := last()
	if !d.Automatic() {
		t.Fatalf("automático: %+v", d)
	}
	wantKind(t, "responde del agente que lo escribió", e.svc.MayApprove(e.ctx, e.p, who(pedro), d), deployments.KindForbidden, "own_change")
	if err := e.svc.MayApprove(e.ctx, e.p, who(e.owner), d); err != nil {
		t.Errorf("otra persona: %v", err)
	}
	if why, err := e.svc.NoApprover(e.ctx, e.p, d); err != nil || why != "" {
		t.Errorf("queda quien apruebe: %q %v", why, err)
	}
	land(7, "olga")
	green = 7
	d = last()
	wantKind(t, "lo escribió", e.svc.MayApprove(e.ctx, e.p, who(e.owner), d), deployments.KindForbidden, "own_change")
	if why, err := e.svc.NoApprover(e.ctx, e.p, d); err != nil || why == "" {
		t.Errorf("no queda nadie: %q %v", why, err)
	}
}

// Donde el entorno lo pone, tampoco lo pedido por una persona lo aprueba quien escribió lo que entra.
func TestAutoresSinVistoBuenoEnLoPedidoPorUnaPersona(t *testing.T) {
	e := setup(t)
	pedro := e.user(t, "pedro", "maintainer")
	ana := e.user(t, "ana", "maintainer")
	e.agent(t, "bot", pedro)
	if err := e.q.UpsertTrunkRecord(e.ctx, store.UpsertTrunkRecordParams{ProjectID: e.p.ID, Tx: 6, Parent: 5, Kind: "land", Agent: "bot", Motive: "cambio", Files: 1,
		LandedAt: pgtype.Timestamptz{Time: time.Now(), Valid: true}}); err != nil {
		t.Fatal(err)
	}
	save := func(excluded bool) {
		t.Helper()
		e.environment(t, deployments.EnvironmentInput{Name: "produccion", NeedsApproval: true, AuthorsExcluded: excluded})
	}
	save(false)
	d, err := e.svc.Request(e.ctx, e.p, who(ana), deployments.Request{Environment: "produccion", Tx: 6})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.svc.MayApprove(e.ctx, e.p, who(pedro), d); err != nil {
		t.Errorf("apagada: %v", err)
	}
	save(true)
	wantKind(t, "responde del agente que lo escribió", e.svc.MayApprove(e.ctx, e.p, who(pedro), d), deployments.KindForbidden, "own_change")
	if err := e.svc.MayApprove(e.ctx, e.p, who(e.owner), d); err != nil {
		t.Errorf("otra persona: %v", err)
	}
	authors, err := e.svc.Authors(e.ctx, e.p, d, []uuid.UUID{pedro.ID, e.owner.ID})
	if err != nil || len(authors) != 1 || authors[0] != pedro.ID {
		t.Errorf("a quién no se le pide: %v %v", authors, err)
	}
}
