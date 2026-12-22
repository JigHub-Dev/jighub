package proposals_test

import (
	"testing"

	"github.com/google/uuid"

	"jighub/internal/proposals"
	"jighub/internal/store"
)

// La lista solo marca lo comprobado de la versión actual de una propuesta abierta del propio proyecto, y no los borradores.
func TestListMarks(t *testing.T) {
	ctx, svc, p, _, ana, _, pool := newEnv(t)
	q := store.New(pool)
	pr, err := svc.Create(ctx, p, ana, readme("marcas"))
	if err != nil {
		t.Fatal(err)
	}
	in := readme("borrador con marcas")
	in.Draft = true
	draft, err := svc.Create(ctx, p, ana, in)
	if err != nil {
		t.Fatal(err)
	}
	set := func(id uuid.UUID, rev int, name, state string) {
		t.Helper()
		if err := q.UpsertProposalCheck(ctx, store.UpsertProposalCheckParams{ProposalID: id, Rev: int32(rev), Name: name, State: state}); err != nil {
			t.Fatal(err)
		}
	}
	list := []proposals.Proposal{pr, draft}
	marks := func(p store.Project) map[uuid.UUID]proposals.ListMark {
		t.Helper()
		m, err := svc.ListMarks(ctx, p, list)
		if err != nil {
			t.Fatal(err)
		}
		return m
	}
	set(pr.ID, pr.Rev+1, "aplica", "fail") // de otra versión: no cuenta
	set(draft.ID, draft.Rev, "aplica", "fail")
	if m := marks(p); len(m) != 0 {
		t.Fatalf("sin comprobaciones de la versión actual no hay marca: %v", m)
	}
	set(pr.ID, pr.Rev, "aplica", "fail")
	if m := marks(p); len(m) != 1 || m[pr.ID] != proposals.MarkClash {
		t.Fatalf("marcas: %v", m)
	}
	across, err := svc.ListMarksAcross(ctx, []proposals.AcrossItem{{Project: p.ID, Proposal: pr}, {Project: uuid.New(), Proposal: draft}})
	if err != nil || len(across) != 1 || across[pr.ID] != proposals.MarkClash {
		t.Fatalf("varios proyectos: %v %v", across, err)
	}
	// Con los números de otro proyecto no sale nada.
	other := p
	other.ID = uuid.New()
	if m := marks(other); len(m) != 0 {
		t.Fatalf("otro proyecto: %v", m)
	}
}
