package approvals_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"jighub/internal/approvals"
	"jighub/internal/authz"
	"jighub/internal/jigd"
	"jighub/internal/store"
)

// El Gate (recheck.go): si al aprobar algo ya no se cumple, a jig no le llega la aprobación sino el rechazo con el porqué, y lo
// tomado para mirar se suelta después de decidir.
func TestAprobarLoQueYaNoPuedeEntrarLoRechaza(t *testing.T) {
	ctx := context.Background()
	q, p, user := heldPull(t)
	mara := user("mara", "maintainer")
	for _, why := range []string{"", "hay cambios pedidos por @eva"} {
		fj := &jigUnaAprobacion{state: "pending"}
		var steps []string
		fj.alDecidir = func() { steps = append(steps, "jig") }
		svc := approvals.Service{Q: q, Authz: authz.New(q), JD: fj.client(t), Gate: func(context.Context, store.Project, jigd.Approval) (approvals.Recheck, error) {
			return approvals.Recheck{Why: why,
				Refused: func(context.Context) { steps = append(steps, "refused") },
				Release: func() { steps = append(steps, "release") }}, nil
		}}
		_, err := svc.Decide(ctx, authz.ActorOf(mara), p, "A1", true, "", "")
		if why == "" {
			if err != nil || !slices.Equal(fj.decided, []string{"approve"}) || !slices.Equal(steps, []string{"jig", "release"}) {
				t.Fatalf("se aprueba: %v %v %v", err, fj.decided, steps)
			}
			continue
		}
		var stale *approvals.StaleError
		if !errors.As(err, &stale) || stale.Why != why || !strings.Contains(err.Error(), "@eva") {
			t.Fatalf("no se aprueba: %v", err)
		}
		if !slices.Equal(fj.decided, []string{"reject"}) || !slices.Equal(steps, []string{"jig", "refused", "release"}) {
			t.Fatalf("se rechaza y después se suelta: %v %v", fj.decided, steps)
		}
		a := jigd.Approval{State: "rejected", Decision: &jigd.ApprovalDecision{Reason: fj.decision["reason"].(string)}}
		if got, ok := approvals.RefusedWhy(a); !ok || got != why {
			t.Fatalf("el motivo en jig: %q %v", got, ok)
		}
	}
}

// Rechazar no pregunta nada, y con la propuesta ocupada no se decide.
func TestElGateSoloMiraAlAprobarYOcupadoNoDecide(t *testing.T) {
	ctx := context.Background()
	q, p, user := heldPull(t)
	mara := user("mara", "maintainer")
	busy := func(context.Context, store.Project, jigd.Approval) (approvals.Recheck, error) {
		return approvals.Recheck{}, approvals.ErrBusy
	}
	fj := &jigUnaAprobacion{state: "pending"}
	svc := approvals.Service{Q: q, Authz: authz.New(q), JD: fj.client(t), Gate: busy}
	if _, err := svc.Decide(ctx, authz.ActorOf(mara), p, "A1", true, "", ""); !errors.Is(err, approvals.ErrBusy) || len(fj.decided) != 0 {
		t.Fatalf("ocupada: %v %v", err, fj.decided)
	}
	if _, err := svc.Decide(ctx, authz.ActorOf(mara), p, "A1", false, "no", ""); err != nil || !slices.Equal(fj.decided, []string{"reject"}) {
		t.Fatalf("rechazar: %v %v", err, fj.decided)
	}
}
