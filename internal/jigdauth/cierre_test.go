package jigdauth

import (
	"context"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/jigd"
	"jighub/internal/store"
)

// proposalTrunkRow deja en la base una propuesta de p con su tronco; retired dice si jighub ya lo dio por cerrado.
func (e *issuerEnv) proposalTrunkRow(t *testing.T, p store.Project, number, gen int, name string, retired bool) {
	t.Helper()
	ctx := context.Background()
	pr, err := e.q.GetProposal(ctx, store.GetProposalParams{ProjectID: p.ID, Number: int32(number)})
	if err != nil {
		pr, err = e.q.InsertProposal(ctx, store.InsertProposalParams{ProjectID: p.ID, Number: int32(number), Title: "x", Trunk: "principal",
			BaseTx: 1, AuthorKind: "user", AuthorID: &e.beto.ID, AuthorName: "beto", AuthorDisplay: "beto"})
	}
	if err != nil {
		t.Fatal(err)
	}
	row, err := e.q.InsertProposalTrunk(ctx, store.InsertProposalTrunkParams{ProposalID: pr.ID, Gen: int32(gen), Name: name, OriginTx: 1})
	if err != nil {
		t.Fatal(err)
	}
	if retired {
		if _, err := e.q.CloseProposalTrunk(ctx, store.CloseProposalTrunkParams{ID: row.ID, CloseReason: "stale"}); err != nil {
			t.Fatal(err)
		}
	}
}

// El servicio solo cierra, con un alcance de esa sola operación, el tronco de una propuesta que jighub abrió y ya retiró.
func TestEmisorCierraUnTroncoRetirado(t *testing.T) {
	e := newIssuerEnv(t)
	e.proposalTrunkRow(t, e.mio, 1, 1, "propuesta/1", true)
	e.proposalTrunkRow(t, e.mio, 1, 2, "propuesta/1-r2", false) // reabierta: su tronco sigue vivo
	e.proposalTrunkRow(t, e.mio, 2, 1, "propuesta/2", false)
	e.proposalTrunkRow(t, e.mio, 3, 1, "v1", true) // un nombre que jighub no da a una propuesta
	e.proposalTrunkRow(t, e.ajeno, 7, 1, "propuesta/7", true)

	const closeMine = "project:mio:trunk_close"
	for _, ctx := range []context.Context{context.Background(), as(authz.ActorOf(e.beto))} {
		c, err := e.ask(t, ctx, jigd.TokenRequest{Scope: closeMine, Retired: "propuesta/1"})
		if err != nil || c.Sub != ServiceHandle || c.Human != "" || c.ActAs != "" || c.Responsible != "" || c.Scope != closeMine {
			t.Fatalf("cerrar un tronco retirado: %+v %v", c, err)
		}
	}

	// Con JIGHUB_PROJECT_CREATION=admin sigue pudiendo: solo quita.
	authz.RestrictCode(e.q)
	t.Cleanup(func() { authz.RestrictCode(nil) })
	if _, err := e.ask(t, context.Background(), jigd.TokenRequest{Scope: closeMine, Retired: "propuesta/1"}); err != nil {
		t.Errorf("con el código cerrado no se cerró un tronco retirado: %v", err)
	}

	for name, req := range map[string]jigd.TokenRequest{
		"tronco vivo":                  {Scope: closeMine, Retired: "propuesta/2"},
		"la reapertura, viva":          {Scope: closeMine, Retired: "propuesta/1-r2"},
		"tronco sin fila":              {Scope: closeMine, Retired: "propuesta/9"},
		"de otro proyecto":             {Scope: closeMine, Retired: "propuesta/7"},
		"proyecto que jighub no tiene": {Scope: "project:otro:trunk_close", Retired: "propuesta/1"},
		"no es de una propuesta":       {Scope: closeMine, Retired: "v1"},
		"principal":                    {Scope: closeMine, Retired: "principal"},
		"nombre con cola":              {Scope: closeMine, Retired: "propuesta/1/x"},
		"sin decir qué tronco":         {Scope: closeMine},
		"la clase entera":              {Scope: "project:mio:trunk", Retired: "propuesta/1"},
		"graft":                        {Scope: "project:mio:graft", Retired: "propuesta/1"},
		"crear un tronco":              {Scope: "project:mio:trunk_create", Retired: "propuesta/1"},
		"un marcador":                  {Scope: "project:mio:mark_create", Retired: "propuesta/1"},
		"todo el proyecto":             {Scope: "project:mio:*", Retired: "propuesta/1"},
		"administrar":                  {Scope: "project:mio:admin", Retired: "propuesta/1"},
		"dos alcances":                 {Scope: closeMine + " project:mio:trunk", Retired: "propuesta/1"},
		"todos los proyectos":          {Scope: "all:trunk_close", Retired: "propuesta/1"},
		"a nombre de una persona":      {Scope: closeMine, Retired: "propuesta/1", Handle: "mara"},
		"declarando un autor":          {Scope: closeMine, Retired: "propuesta/1", ActAs: "beto"},
		"persona que pide trunk_close": {Scope: closeMine, Handle: "mara"},
	} {
		if c, err := e.ask(t, as(authz.ActorOf(e.mara)), req); err == nil {
			t.Errorf("%s: se emitió %+v", name, c)
		}
	}
}
