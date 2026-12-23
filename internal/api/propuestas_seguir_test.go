package api_test

import (
	"context"
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/proposals"
	"jighub/internal/store"
)

func TestSeguirPropuestaPorLaAPI(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	cs := conv.New(f.pool, f.q)
	svc := proposals.New(f.pool, f.q, &apiJig{}, cs, nil)
	cs.Register(svc.Kind())
	svc.SetAccess(authz.New(f.q))
	f.a.SetTools(api.Tools{Conv: cs})
	f.a.SetProposals(api.ProposalTools{Props: svc})
	row, err := f.q.InsertProposal(ctx, store.InsertProposalParams{ProjectID: f.pub.ID, Number: 1, Title: "una", Trunk: "principal", BaseTx: 1,
		AuthorKind: "user", AuthorName: "beto", AuthorDisplay: "Beto"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.q.InsertProposalRevision(ctx, store.InsertProposalRevisionParams{ProposalID: row.ID, Rev: 1, BaseTx: 1, ByName: "beto", Files: 1}); err != nil {
		t.Fatal(err)
	}
	tok := f.token(t, f.ana, f.ana, authz.ProjectRead)
	const one = "/api/v1/projects/acme/abierto/proposals/1"
	estado := func(want any) {
		t.Helper()
		code, obj, _, _ := f.get(one, tok)
		if code != 200 || obj["subscription"] != want {
			t.Fatalf("detalle: %d %v, se esperaba %v", code, obj["subscription"], want)
		}
	}
	estado(nil)
	if code, obj, _ := f.send("PUT", one+"/subscription", tok, ""); code != 200 || obj["state"] != "subscribed" {
		t.Fatalf("seguir: %d %v", code, obj)
	}
	estado("subscribed")
	for _, s := range []string{"muted", "muted_all"} {
		if code, obj, _ := f.send("PUT", one+"/subscription", tok, `{"state":"`+s+`"}`); code != 200 || obj["state"] != s {
			t.Fatalf("%s: %d %v", s, code, obj)
		}
		estado(s)
	}
	if code, _, _ := f.send("PUT", one+"/subscription", tok, `{"state":"otra"}`); code != 422 {
		t.Fatalf("estado desconocido: %d", code)
	}
	if code, _, _ := f.send("DELETE", one+"/subscription", tok, ""); code != 204 {
		t.Fatalf("quitar: %d", code)
	}
	estado(nil)
	if code, _, _ := f.send("PUT", one+"/subscription", "", ""); code != 401 {
		t.Fatalf("sin token: %d", code)
	}
	if code, _, _ := f.send("PUT", "/api/v1/projects/acme/abierto/proposals/99/subscription", tok, ""); code != 404 {
		t.Fatalf("propuesta que no existe: %d", code)
	}
}
