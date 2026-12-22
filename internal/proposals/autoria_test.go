package proposals_test

import (
	"testing"

	"github.com/google/uuid"

	"jighub/internal/conv"
	"jighub/internal/proposals"
	"jighub/internal/store"
)

func (e *trunkEnv) wantAuthorship(trunk string, tx uint64, author, merger store.User) {
	e.t.Helper()
	c, err := e.q.GetChangeAuthorship(e.ctx, store.GetChangeAuthorshipParams{ProjectID: e.p.ID, Trunk: trunk, Tx: int64(tx)})
	if err != nil {
		e.t.Fatalf("%s@%d sin autoría: %v", trunk, tx, err)
	}
	id := func(p *uuid.UUID) uuid.UUID {
		if p == nil {
			return uuid.Nil
		}
		return *p
	}
	if id(c.AuthorID) != author.ID || id(c.MergerID) != merger.ID || c.Source != "jighub" {
		e.t.Fatalf("%s@%d: autor %s, unió %s (%s); quiero %s y %s", trunk, tx, id(c.AuthorID), id(c.MergerID), c.Source, author.Handle, merger.Handle)
	}
}

// Cada versión en el tronco de la propuesta, la unión y la sugerencia aplicada quedan con las cuentas, no con los nombres.
func TestAuthorshipOfProposalsAndSuggestions(t *testing.T) {
	e := newTrunkEnv(t)
	pr := e.propose("Guía", proposals.FileInput{Path: "docs/guia.md", Content: []byte("# Guía\n")})
	e.wantAuthorship("propuesta/1", 2, e.ana, e.ana)

	// La versión que sube otra persona sigue siendo de quien propuso, y consta quién la subió.
	if _, err := e.svc.AddRevision(e.ctx, e.p, e.carmen, pr.Number, proposals.Input{Files: []proposals.FileInput{{Path: "docs/guia.md", Content: []byte("# Guía v2\n")}}}); err != nil {
		t.Fatal(err)
	}
	e.wantAuthorship("propuesta/1", 3, e.ana, e.carmen)

	res, err := e.svc.Merge(e.ctx, e.p, "/equipo/app", e.carmen, pr.Number, revOf(e.ctx, e.svc, e.p, pr.Number))
	if err != nil || res.Tx == 0 {
		t.Fatalf("Merge: %+v %v", res, err)
	}
	e.wantAuthorship("", res.Tx, e.ana, e.carmen)

	// Sugerencia sobre un cambio: es de la cuenta que la comentó.
	o, err := e.q.GetOrgBySlug(e.ctx, "equipo")
	if err != nil {
		t.Fatal(err)
	}
	sub := conv.Subject{Project: conv.Project{ID: e.p.ID, OrgID: o.ID, OrgSlug: "equipo", Slug: "app"}, Kind: "land", Key: "1"}
	cm, err := e.cs.AddComment(e.ctx, sub, conv.User(e.ana.ID, "ana"), conv.CommentInput{Body: "```suggestion\n# App\n```"})
	if err != nil {
		t.Fatal(err)
	}
	out, err := e.svc.ApplySuggestionToChange(e.ctx, e.p, e.carmen, proposals.Suggestion{ID: cm.ID, Path: "README.md", At: res.Tx, Line: 1, Original: "# app", Lines: []string{"# App"}, By: "ana"})
	if err != nil || out.Tx == 0 {
		t.Fatalf("ApplySuggestionToChange: %+v %v", out, err)
	}
	e.wantAuthorship("", out.Tx, e.ana, e.carmen)
}
