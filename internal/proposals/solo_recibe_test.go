package proposals_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/dbtest"
	"jighub/internal/proposals"
	"jighub/internal/store"
	"jighub/internal/trunks"
)

// linkedJig es el jig de un proyecto enlazado (`jig push`) mientras on.
type linkedJig struct {
	*fakeJig
	on *bool
}

func (j linkedJig) ReceiveOnly(context.Context, string) bool { return *j.on }

// Un proyecto que solo recibe no admite abrir, versionar, repartir ni reabrir: lo ya abierto se cierra, y al desenlazarlo vuelve
// a admitir.
func TestEnlazadoNoAdmitePropuestasNuevas(t *testing.T) {
	pool := dbtest.Pool(t)
	ctx := context.Background()
	q := store.New(pool)
	org, _ := q.UpsertOrg(ctx, store.UpsertOrgParams{Slug: "equipo", Name: "Equipo"})
	p, err := q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: "app", Name: "app", JigdProject: "app", Visibility: "public"})
	if err != nil {
		t.Fatal(err)
	}
	ana, _ := q.CreateUser(ctx, store.CreateUserParams{Handle: "ana", DisplayName: "Ana"})
	fj := newFake(t)
	fj.seed("app", map[string]string{"a.txt": "a\n"})
	linked := false
	cs := conv.New(pool, q)
	svc := proposals.New(pool, q, linkedJig{fj, &linked}, cs, trunks.New(q, noTrunks{}))
	svc.SetAccess(authz.New(q))
	cs.Register(svc.Kind())
	open := func() (proposals.Proposal, error) {
		return svc.Create(ctx, p, ana, proposals.Input{Title: "Cambio", Files: []proposals.FileInput{{Path: "a.txt", Content: []byte("b\n")}}})
	}
	before, err := open()
	if err != nil {
		t.Fatal(err)
	}

	linked = true
	if _, err := open(); !errors.Is(err, proposals.ErrReceiveOnly) || err.Error() != authz.ReceiveOnlyProposalPhrase {
		t.Fatalf("abrir: %v", err)
	}
	if _, err := svc.Split(ctx, p, ana, before.Number, proposals.SplitInput{Version: before.Rev, Groups: []proposals.SplitGroup{{}}}); !errors.Is(err, proposals.ErrReceiveOnly) {
		t.Fatalf("repartir: %v", err)
	}
	next := proposals.Input{BaseTx: before.BaseTx, Files: []proposals.FileInput{{Path: "a.txt", Content: []byte("c\n")}}}
	if _, err := svc.AddRevision(ctx, p, ana, before.Number, next); !errors.Is(err, proposals.ErrReceiveOnly) {
		t.Fatalf("subir una versión: %v", err)
	}
	if _, err := svc.Rebase(ctx, p, ana, before.Number, before.Rev); !errors.Is(err, proposals.ErrReceiveOnly) {
		t.Fatalf("poner al día: %v", err)
	}
	if _, err := svc.ApplySuggestion(ctx, p, ana, before.Number, before.Rev); !errors.Is(err, proposals.ErrReceiveOnly) {
		t.Fatalf("aplicar sugerencias: %v", err)
	}
	actor := authz.ActorOf(ana)
	if err := svc.Close(ctx, p, ana, before.Number, proposals.ReasonAuthor, ""); err != nil {
		t.Fatalf("lo abierto se cierra: %v", err)
	}
	if err := svc.Reopen(ctx, p, actor, before.Number); !errors.Is(err, proposals.ErrReceiveOnly) {
		t.Fatalf("reabrir: %v", err)
	}
	closed, err := svc.Get(ctx, p, before.Number)
	if err != nil {
		t.Fatal(err)
	}
	m, err := svc.ToMerge(ctx, p, closed, proposals.Asker{User: ana}, nil)
	if err != nil || len(m.Items) != 1 || m.Items[0].Detail != authz.ReceiveOnlyPhrase || strings.Contains(m.Items[0].Action, "Reábrela") {
		t.Fatalf("qué falta no manda a reabrir lo que se niega: %+v %v", m.Items, err)
	}

	linked = false
	if _, err := open(); err != nil {
		t.Fatalf("desenlazado vuelve a admitir: %v", err)
	}
}
