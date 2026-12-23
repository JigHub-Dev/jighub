package community_test

import (
	"errors"
	"slices"
	"testing"
	"time"

	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/store"
)

// La ayuda sin commits sale en «quién contribuye»; quien la recibe puede quitarse y entonces nadie vuelve a anotarla.
func TestAyudaReconocida(t *testing.T) {
	e := newEnv(t)
	p := e.publico(t, "gracias")
	muda, err := e.q.CreateUser(e.ctx, store.CreateUserParams{Handle: "muda", DisplayName: "muda"})
	if err != nil {
		t.Fatal(err)
	}
	ana, suya := authz.ActorOf(e.ana), authz.ActorOf(muda)
	listed := func() []community.Contributor {
		t.Helper()
		from, to := community.ContributorWindow(90, time.Now().Add(time.Minute))
		got, err := e.svc.Contributors(e.ctx, authz.Anonymous(), p, from, to)
		if err != nil {
			t.Fatal(err)
		}
		return got.People
	}

	for _, k := range []string{community.CreditTesting, "documentar"} {
		if _, err := e.svc.AddCredit(e.ctx, ana, p, "@muda", k); err != nil {
			t.Fatal(err)
		}
	}
	want := []string{community.CreditDocumenting, community.CreditTesting}
	if got := listed(); len(got) != 1 || got[0].Handle != "muda" || !slices.Equal(got[0].Recognized, want) || len(got[0].Does) != 0 {
		t.Fatalf("anotada: %+v", got)
	}

	// Quien no mantiene no quita lo de otra cuenta.
	if _, err := e.svc.RemoveCredit(e.ctx, authz.ActorOf(e.beto), p, "muda", "", false); !errors.Is(err, community.ErrCreditNotYours) {
		t.Fatalf("de otra: %v", err)
	}
	if declined, err := e.svc.RemoveCredit(e.ctx, suya, p, "muda", "", false); err != nil || !declined {
		t.Fatalf("quitarse: %v %v", declined, err)
	}
	if got := listed(); len(got) != 0 {
		t.Fatalf("quitada y sigue: %+v", got)
	}
	if _, err := e.svc.AddCredit(e.ctx, ana, p, "muda", community.CreditAnswering); !errors.Is(err, community.ErrCreditDeclined) {
		t.Fatalf("volver a anotarla: %v", err)
	}
	if err := e.svc.RestoreCredits(e.ctx, ana, p, "muda"); !errors.Is(err, community.ErrCreditNotYours) {
		t.Fatalf("la devuelve quien mantiene: %v", err)
	}
	if err := e.svc.RestoreCredits(e.ctx, suya, p, "muda"); err != nil {
		t.Fatal(err)
	}
	if got := listed(); len(got) != 1 {
		t.Fatalf("de vuelta: %+v", got)
	}
	if _, err := e.svc.RemoveCredit(e.ctx, ana, p, "muda", "", true); err != nil {
		t.Fatal(err)
	}
	if got := listed(); len(got) != 0 {
		t.Fatalf("borrada: %+v", got)
	}
}
