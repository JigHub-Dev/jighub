package proposals_test

import (
	"context"
	"errors"
	"sync"
	"testing"

	"jighub/internal/proposals"
)

func TestAbrirDosVecesLoMismoNoCreaDos(t *testing.T) {
	ctx, svc, p, _, ana, carmen, pool := newEnv(t)
	count := func() (n int) {
		t.Helper()
		if err := pool.QueryRow(context.Background(), "SELECT count(*) FROM proposals").Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	first, err := svc.Create(ctx, p, ana, readme("uno"))
	if err != nil || first.AlreadyOpen {
		t.Fatalf("la primera: %+v %v", first, err)
	}
	again, err := svc.Create(ctx, p, ana, readme("uno"))
	if err != nil || !again.AlreadyOpen || again.Number != first.Number || count() != 1 {
		t.Fatalf("repetida: %+v %v", again, err)
	}

	changed := readme("uno")
	changed.Files[0].Content = []byte("# app\notra cosa\n")
	body := readme("uno")
	body.Body = "Un texto"
	if _, err := svc.Create(ctx, p, ana, body); err != nil { // no tenía descripción: se guarda
		t.Fatal(err)
	}
	body.Body = "Otro texto"
	draft := readme("uno") // la abierta está lista: pedir borrador no puede darse por hecho
	draft.Draft = true
	for name, in := range map[string]proposals.Input{"otros cambios": changed, "otra descripción": body, "pide borrador": draft} {
		var open *proposals.AlreadyOpenError
		if _, err := svc.Create(ctx, p, ana, in); !errors.As(err, &open) || open.Number != first.Number || !proposals.IsUserError(err) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if count() != 1 {
		t.Fatalf("no debía guardarse nada: %d", count())
	}

	// La de otra cuenta no se junta ni se nombra, y con la anterior cerrada se abre otra.
	other, err := svc.Create(ctx, p, carmen, readme("uno"))
	if err != nil || other.AlreadyOpen || other.Number == first.Number {
		t.Fatalf("de otra cuenta: %+v %v", other, err)
	}
	if _, err := pool.Exec(context.Background(), "UPDATE proposals SET state = 'closed', close_reason = 'author' WHERE number = $1", first.Number); err != nil {
		t.Fatal(err)
	}
	next, err := svc.Create(ctx, p, ana, readme("uno"))
	if err != nil || next.AlreadyOpen || next.Number == first.Number {
		t.Fatalf("tras cerrar: %+v %v", next, err)
	}
}

func TestDosAperturasIgualesALaVezDejanUna(t *testing.T) {
	ctx, svc, p, _, ana, _, _ := newEnv(t)
	var wg sync.WaitGroup
	var got [2]proposals.Proposal
	var errs [2]error
	for i := range got {
		wg.Go(func() { got[i], errs[i] = svc.Create(ctx, p, ana, readme("a la vez")) })
	}
	wg.Wait()
	if errs[0] != nil || errs[1] != nil || got[0].Number != got[1].Number || got[0].AlreadyOpen == got[1].AlreadyOpen {
		t.Fatalf("%+v %v / %+v %v", got[0], errs[0], got[1], errs[1])
	}
}
