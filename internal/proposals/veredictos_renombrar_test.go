package proposals_test

import (
	"testing"

	"jighub/internal/authz"
	"jighub/internal/proposals"
	"jighub/internal/store"
)

// El ataque: participo en una propuesta, cambio de nombre e intento aprobarla. Sigue siendo en parte mía, conste por mi cuenta
// (subí una versión) o solo por mi nombre de jig (lo traído de otro proyecto), y mi nombre de antes no lo hereda nadie.
func TestRevisarCambiarDeNombreNoQuitaLaParticipacion(t *testing.T) {
	e := newAutoEnv(t)
	e.require(false)
	e.push(e.carmen, "package main // de carmen\n")
	// De diego solo consta el nombre.
	if err := e.q.AddProposalContributors(e.ctx, store.AddProposalContributorsParams{ID: e.pr.ID, Names: []string{e.diego.Handle}}); err != nil {
		t.Fatal(err)
	}
	for _, u := range []*store.User{&e.carmen, &e.diego} {
		old := u.Handle
		renamed, err := e.q.RenameUserHandle(e.ctx, store.RenameUserHandleParams{NewHandle: old + "-nueva", ID: u.ID})
		if err != nil {
			t.Fatal(err)
		}
		if err := e.q.AddRenamedName(e.ctx, store.AddRenamedNameParams{Kind: "user", Slug: old, Subject: u.ID, RenamedBy: &u.ID}); err != nil {
			t.Fatal(err)
		}
		if _, err := e.q.CreateUser(e.ctx, store.CreateUserParams{Handle: old, DisplayName: "otra"}); err == nil {
			t.Fatalf("«%s» no lo toma otra cuenta", old)
		}
		*u = renamed
		_, related, err := e.svc.ReviewRelation(e.ctx, e.p, renamed, e.now())
		if err != nil || !related {
			t.Fatalf("%s sigue habiendo puesto algo: %v %v", renamed.Handle, related, err)
		}
		if _, err := e.svc.SubmitVerdict(e.ctx, e.p, renamed, e.pr.Number, proposals.VerdictInput{
			Version: 2, Verdict: proposals.VerdictApprove, Actor: authz.ActorOf(renamed)}); !proposals.IsUserError(err) {
			t.Fatalf("%s no da el visto bueno: %v", renamed.Handle, err)
		}
	}
	if err := e.merge(2); err == nil {
		t.Fatal("sin visto bueno de otra persona no se une")
	}
}
