package proposals_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/jigd"
	"jighub/internal/proposals"
	"jighub/internal/trunks"
)

// quienJig contesta `verify_status` con lo que la prueba ponga.
type quienJig struct {
	*trunkJig
	v   jigd.VerifyStatus
	err error
}

func (q *quienJig) VerifyStatus(context.Context, string) (jigd.VerifyStatus, error) {
	return q.v, q.err
}

func TestLaPromesaDePruebasSoloConQuienPruebe(t *testing.T) {
	e := newTrunkEnv(t)
	conTronco := e.propose("Saludo", proposals.FileInput{Path: "main.go", Content: []byte("package main // hola\n")})
	borrador, err := e.svc.Create(e.ctx, e.p, e.ana, proposals.Input{Title: "Sin tronco", Draft: true,
		Files: []proposals.FileInput{{Path: "README.md", Content: []byte("# otra\n")}}})
	if err != nil {
		t.Fatal(err)
	}
	j := &quienJig{trunkJig: e.tj}
	svc := proposals.New(e.pool, e.q, j, e.cs, trunks.New(e.q, noTrunks{}))
	svc.SetTrunkSyncInline(true)
	svc.SetAccess(authz.New(e.q))
	verde := func(pr proposals.Proposal) string {
		t.Helper()
		cs, err := svc.Checks(e.ctx, e.p, pr)
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range cs {
			if c.Name == "verde" {
				return c.Detail
			}
		}
		t.Fatalf("sin comprobación del verde: %+v", cs)
		return ""
	}
	unida := conTronco
	unida.State, unida.MergedTx = proposals.StateMerged, 9

	yes, no := true, false
	promesas := []string{"la prueba y, si falla", "está probando", "el servidor la prueba"}

	j.v = jigd.VerifyStatus{Enabled: true, Mode: "idle", CanRun: &yes}
	for pr, want := range map[*proposals.Proposal]string{&borrador: "la prueba y, si falla", &conTronco: "está probando", &unida: "el servidor la prueba"} {
		if got := verde(*pr); !strings.Contains(got, want) {
			t.Errorf("con quien pruebe falta %q: %s", want, got)
		}
	}

	j.v = jigd.VerifyStatus{Enabled: true, Mode: "idle", CanRun: &no}
	for _, pr := range []proposals.Proposal{borrador, conTronco, unida} {
		if got := verde(pr); !strings.Contains(got, jigd.NadiePrueba) {
			t.Errorf("sin quien pruebe hay que decirlo: %s", got)
		}
	}
	// Sin tronco todavía tampoco queda «pendiente»: «qué falta» mandaría esperar un resultado que no va a llegar.
	if cs, err := svc.Checks(e.ctx, e.p, borrador); err != nil {
		t.Fatal(err)
	} else {
		for _, c := range cs {
			if c.Name == "verde" && c.State != "info" {
				t.Errorf("sin quien pruebe: %+v", c)
			}
		}
	}

	// Una máquina asignada y apagada desde anoche no es «nadie»; vista hace más de una semana, sí.
	var runner string
	if err := e.pool.QueryRow(e.ctx, `INSERT INTO runners (org_id, owner_user_id, name, jkt, public_jwk, last_seen_at)
		VALUES ($1, $2, 'mac', 'k', '{}', now() - interval '1 day') RETURNING id::text`, e.p.OrgID, e.carmen.ID).Scan(&runner); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(e.ctx, `INSERT INTO runner_projects (runner_id, project_id, org_id) VALUES ($1, $2, $3)`, runner, e.p.ID, e.p.OrgID); err != nil {
		t.Fatal(err)
	}
	for _, pr := range []proposals.Proposal{borrador, conTronco, unida} {
		if got := verde(pr); !strings.Contains(got, jigd.ProbaraAlConectar) || strings.Contains(got, jigd.NadiePrueba) {
			t.Errorf("máquina apagada: %s", got)
		}
	}
	if _, err := e.pool.Exec(e.ctx, `UPDATE runners SET last_seen_at = now() - interval '8 days'`); err != nil {
		t.Fatal(err)
	}
	if got := verde(conTronco); !strings.Contains(got, jigd.NadiePrueba) {
		t.Errorf("sin señales en una semana: %s", got)
	}

	j.err = errors.New("jigd no contesta")
	for _, pr := range []proposals.Proposal{borrador, conTronco, unida} {
		got := verde(pr)
		for _, p := range append(promesas, jigd.NadiePrueba, jigd.ProbaraAlConectar) {
			if strings.Contains(got, p) {
				t.Errorf("sin saberlo no se promete ni se afirma %q: %s", p, got)
			}
		}
	}
}

// Una máquina cuya dueña dejó de administrar el proyecto sigue conectándose, pero su token ya no lo incluye: no es «quien pruebe».
func TestSoloCuentaLaMaquinaCuyaDuenaAunAdministra(t *testing.T) {
	e := newTrunkEnv(t)
	pr := e.propose("Saludo", proposals.FileInput{Path: "main.go", Content: []byte("package main // hola\n")})
	no := false
	j := &quienJig{trunkJig: e.tj, v: jigd.VerifyStatus{Enabled: true, Mode: "idle", CanRun: &no}}
	svc := proposals.New(e.pool, e.q, j, e.cs, trunks.New(e.q, noTrunks{}))
	svc.SetAccess(authz.New(e.q))
	var runner string
	if err := e.pool.QueryRow(e.ctx, `INSERT INTO runners (org_id, owner_user_id, name, jkt, public_jwk, last_seen_at)
		VALUES ($1, $2, 'mac', 'k', '{}', now()) RETURNING id::text`, e.p.OrgID, e.carmen.ID).Scan(&runner); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(e.ctx, `INSERT INTO runner_projects (runner_id, project_id, org_id) VALUES ($1, $2, $3)`, runner, e.p.ID, e.p.OrgID); err != nil {
		t.Fatal(err)
	}
	verde := func() string {
		t.Helper()
		cs, err := svc.Checks(e.ctx, e.p, pr)
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range cs {
			if c.Name == "verde" {
				return c.Detail
			}
		}
		t.Fatalf("sin comprobación del verde: %+v", cs)
		return ""
	}
	if got := verde(); !strings.Contains(got, jigd.ProbaraAlConectar) {
		t.Errorf("con la dueña administrando se espera a la máquina: %s", got)
	}
	if _, err := e.pool.Exec(e.ctx, `UPDATE org_members SET role = 'contributor' WHERE user_id = $1`, e.carmen.ID); err != nil {
		t.Fatal(err)
	}
	if got := verde(); !strings.Contains(got, jigd.NadiePrueba) {
		t.Errorf("sin permiso de la dueña no hay quien pruebe: %s", got)
	}
}
