package community_test

import (
	"testing"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/codeowners"
	"jighub/internal/store"
)

// Las reglas salen en su orden con sus responsables; quién mantiene solo lo ve quien es del proyecto.
func TestAQuienPreguntar(t *testing.T) {
	e := newEnv(t)
	p := e.publico(t, "partes")
	// Quién mantiene solo lo ve quien es del proyecto: ana lo es.
	if err := e.q.UpsertOrgMember(e.ctx, store.UpsertOrgMemberParams{OrgID: e.org.ID, UserID: e.ana.ID, Role: "maintainer"}); err != nil {
		t.Fatal(err)
	}
	file := codeowners.Parse("* @ana\n/docs/ @nadie @acme/web\n/sin-dueno/\n")
	got, err := e.svc.AreaOwners(e.ctx, authz.Anonymous(), p, 7, file, []uuid.UUID{e.ana.ID})
	if err != nil {
		t.Fatal(err)
	}
	if !got.Codeowners || got.Tx != 7 || len(got.Areas) != 3 || len(got.Areas[1].Owners) != 2 || !got.Areas[1].Owners[1].Team || len(got.Areas[2].Owners) != 0 {
		t.Fatalf("reglas: %+v", got)
	}
	if got.Areas[1].Owners[0].Profile || got.Maintainers != nil {
		t.Fatalf("un anónimo no abre perfiles que no existen ni ve quién mantiene: %+v", got)
	}
	got, err = e.svc.AreaOwners(e.ctx, authz.ActorOf(e.ana), p, 7, nil, []uuid.UUID{e.ana.ID})
	if err != nil {
		t.Fatal(err)
	}
	if got.Codeowners || len(got.Areas) != 0 || len(got.Maintainers) != 1 {
		t.Fatalf("sin CODEOWNERS y siendo del proyecto: %+v", got)
	}
}
