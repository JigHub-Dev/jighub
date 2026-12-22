package proposals_test

import (
	"strings"
	"testing"

	"jighub/internal/proposals"
	"jighub/internal/store"
)

// asignar pone una máquina de owner a probar el proyecto. Sin `last_seen_at`: una que aún no se conectó también cuenta.
func (e *trunkEnv) asignar(owner store.User, name string) {
	e.t.Helper()
	var id string
	if err := e.pool.QueryRow(e.ctx, `INSERT INTO runners (org_id, owner_user_id, name, jkt, public_jwk)
		VALUES ($1, $2, $3, $3, '{}') RETURNING id::text`, e.p.OrgID, owner.ID, name).Scan(&id); err != nil {
		e.t.Fatal(err)
	}
	if _, err := e.pool.Exec(e.ctx, `INSERT INTO runner_projects (runner_id, project_id, org_id) VALUES ($1, $2, $3)`, id, e.p.ID, e.p.OrgID); err != nil {
		e.t.Fatal(err)
	}
}

func (e *trunkEnv) deFuera() proposals.Proposal {
	e.t.Helper()
	eva, err := e.q.CreateUser(e.ctx, store.CreateUserParams{Handle: "eva", DisplayName: "Eva"})
	if err != nil {
		e.t.Fatal(err)
	}
	pr, err := e.svc.Create(e.ctx, e.p, eva, proposals.Input{Title: "De fuera", Files: []proposals.FileInput{{Path: "nuevo.txt", Content: []byte("uno\n")}}})
	if err != nil {
		e.t.Fatal(err)
	}
	return pr
}

// En la máquina de ana no corre código de fuera porque lo apruebe otra persona que mantiene el proyecto.
func TestElCodigoDeFueraNoLlegaALaMaquinaDeOtraPersona(t *testing.T) {
	e := newTrunkEnv(t)
	e.asignar(e.ana, "mini")
	pr := e.deFuera()

	err := e.svc.ApproveChecks(e.ctx, e.p, e.carmen, pr.Number, pr.Rev)
	if !proposals.IsUserError(err) || !strings.Contains(err.Error(), "@ana") {
		t.Fatalf("carmen no es la dueña de la máquina: %v", err)
	}
	if len(e.tj.landAuthor) != 0 || !e.svc.NeedsRunApproval(e.ctx, e.p, pr) {
		t.Fatalf("el código de fuera subió a jig: %d lands", len(e.tj.landAuthor))
	}
	if err := e.svc.ApproveChecks(e.ctx, e.p, e.ana, pr.Number, pr.Rev); err != nil {
		t.Fatal(err)
	}
	if len(e.tj.landAuthor) != 1 {
		t.Fatalf("su dueña sí puede: %d lands", len(e.tj.landAuthor))
	}
}

func TestConMaquinasDeDosPersonasElCodigoDeFueraNoSePrueba(t *testing.T) {
	e := newTrunkEnv(t)
	e.asignar(e.ana, "mini")
	e.asignar(e.carmen, "pc")
	pr := e.deFuera()
	for _, who := range []store.User{e.ana, e.carmen} {
		if err := e.svc.ApproveChecks(e.ctx, e.p, who, pr.Number, pr.Rev); !proposals.IsUserError(err) {
			t.Fatalf("@%s decidió por la otra: %v", who.Handle, err)
		}
	}
	if len(e.tj.landAuthor) != 0 {
		t.Fatalf("el código de fuera subió a jig: %d lands", len(e.tj.landAuthor))
	}
}

// Una aprobación dada antes de que hubiera máquina no vale para la que se asigna después.
func TestAprobacionAnteriorALaMaquinaDeOtraPersona(t *testing.T) {
	e := newTrunkEnv(t)
	pr := e.deFuera()
	if err := e.svc.ApproveChecks(e.ctx, e.p, e.carmen, pr.Number, pr.Rev); err != nil {
		t.Fatal(err)
	}
	e.asignar(e.ana, "mini")
	got, err := e.svc.Get(e.ctx, e.p, pr.Number)
	if err != nil {
		t.Fatal(err)
	}
	if !e.svc.NeedsRunApproval(e.ctx, e.p, got) {
		t.Fatal("la aprobación de carmen sigue valiendo para la máquina de ana")
	}
}

func TestRunnerVeto(t *testing.T) {
	for _, c := range []struct {
		owners []string
		handle string
		veto   bool
	}{{nil, "", false}, {[]string{"ana"}, "ana", false}, {[]string{"ana"}, "beto", true}, {[]string{"ana"}, "", true}, {[]string{"ana", "beto"}, "ana", true}} {
		if got := proposals.RunnerVeto(c.owners, c.handle) != ""; got != c.veto {
			t.Errorf("RunnerVeto(%v, %q): %v", c.owners, c.handle, got)
		}
	}
}
