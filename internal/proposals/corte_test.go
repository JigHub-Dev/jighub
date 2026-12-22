package proposals_test

import (
	"context"
	"testing"

	"jighub/internal/proposals"
	"jighub/internal/store"
)

// Ataque: quien pulsa «Unir» corta la petición cuando el `land` ya está en jig. La propuesta quedaba abierta sin saber que jig la
// había retenido (se podía cambiar y aprobar después la versión vieja) o que ya había entrado.
func TestCortarAlUnirNoPierdeLaRetencionNiLaUnion(t *testing.T) {
	for _, hold := range []string{"A1", ""} {
		ctx, svc, p, fj, ana, carmen, pool := newEnv(t)
		setRole(t, store.New(pool), p, carmen, "maintainer") // unir pide poder hacer land
		pr, err := svc.Create(ctx, p, ana, readme("zona"))
		if err != nil {
			t.Fatal(err)
		}
		cortada, cortar := context.WithCancel(ctx)
		fj.holdBy, fj.beforeLand = hold, cortar
		res, err := svc.Merge(cortada, p, "/equipo/app", carmen, pr.Number, revOf(ctx, svc, p, pr.Number))
		if err != nil {
			t.Fatalf("retenida %q: %+v %v", hold, res, err)
		}
		got, err := svc.Get(ctx, p, pr.Number)
		if err != nil {
			t.Fatal(err)
		}
		if hold != "" && got.PendingApproval != hold {
			t.Fatalf("jig la retuvo (%s) y la propuesta no lo sabe: %q", hold, got.PendingApproval)
		}
		if hold == "" && (got.State != proposals.StateMerged || got.MergedTx != res.Tx) {
			t.Fatalf("entró como @%d y la propuesta sigue %s", res.Tx, got.State)
		}
	}
}

// Lo mismo por el injerto del tronco corto.
func TestCortarAlInjertarNoPierdeLaRetencion(t *testing.T) {
	e := newTrunkEnv(t)
	pr := e.propose("Guía", proposals.FileInput{Path: "docs/a.md", Content: []byte("a\n")})
	version := revOf(e.ctx, e.svc, e.p, pr.Number)
	cortada, cortar := context.WithCancel(e.ctx)
	e.tj.holdBy, e.tj.beforeGraft = "A7", cortar
	res, err := e.svc.Merge(cortada, e.p, "/equipo/app", e.carmen, pr.Number, version)
	got, gerr := e.svc.Get(e.ctx, e.p, pr.Number)
	if err != nil || gerr != nil || !res.Pending || got.PendingApproval != "A7" {
		t.Fatalf("unir: %+v %v; propuesta: %q %v", res, err, got.PendingApproval, gerr)
	}
}

// Si la retención no se puede anotar, «Unir» no contesta que todo fue bien.
func TestRetencionSinAnotarNoSeCalla(t *testing.T) {
	ctx, svc, p, fj, ana, carmen, pool := newEnv(t)
	setRole(t, store.New(pool), p, carmen, "maintainer") // unir pide poder hacer land
	pr, err := svc.Create(ctx, p, ana, readme("zona"))
	if err != nil {
		t.Fatal(err)
	}
	id, by := "A9", "carmen"
	fj.holdBy, fj.beforeLand = "A1", func() {
		if _, err := store.New(pool).SetProposalPending(ctx, store.SetProposalPendingParams{ProjectID: p.ID, Number: int32(pr.Number), PendingApproval: &id, PendingByID: &carmen.ID, PendingByName: &by}); err != nil {
			t.Fatal(err)
		}
	}
	if res, err := svc.Merge(ctx, p, "/equipo/app", carmen, pr.Number, revOf(ctx, svc, p, pr.Number)); !proposals.IsUserError(err) {
		t.Fatalf("la retención A1 se perdió en silencio: %+v %v", res, err)
	}
}
