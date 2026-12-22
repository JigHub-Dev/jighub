package autoria_test

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/autoria"
	"jighub/internal/dbtest"
	"jighub/internal/rls"
	"jighub/internal/store"
)

func (e *env) sueltos(t *testing.T, org uuid.UUID) []string {
	t.Helper()
	rows, err := e.svc.Sueltos(e.ctx, []uuid.UUID{org})
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, r := range rows {
		out = append(out, r.Name)
	}
	slices.Sort(out)
	return out
}

func (e *env) auditados(t *testing.T, action string) int {
	t.Helper()
	var n int
	if err := e.pool.QueryRow(e.ctx, "SELECT count(*) FROM audit_events WHERE action = $1", action).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// otraOrg es una organización que ana no administra, con un proyecto y un land de «ajeno» y otro de «uno».
func (e *env) otraOrg(t *testing.T) store.Organization {
	t.Helper()
	org, err := e.q.CreateOrg(e.ctx, store.CreateOrgParams{Slug: "otra", Name: "Otra"})
	if err != nil {
		t.Fatal(err)
	}
	p, err := e.q.EnsureProject(e.ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: "dos", Name: "dos", JigdProject: "dos", Visibility: "private"})
	if err != nil {
		t.Fatal(err)
	}
	mine := e.proj
	e.proj = p
	e.land(t, 1, "ajeno", "")
	e.land(t, 2, "uno", "")
	e.proj = mine
	return org
}

func TestVincularYQuitarEnLote(t *testing.T) {
	e := newEnv(t)
	other := e.otraOrg(t)
	e.land(t, 1, "Uno/sub", "")
	e.land(t, 2, "uno", "Carmen")
	e.land(t, 3, "pequeñas", "")
	e.land(t, 4, "git", "Autora De Git")
	e.land(t, 5, "git-push", "")
	e.land(t, 6, "antiguo", "") // traído de git con sus trailers de jig
	e.land(t, 7, "jigd", "")
	if err := e.q.AddSourceCommits(e.ctx, store.AddSourceCommitsParams{ProjectID: e.proj.ID, Shas: []string{"abc"}, Txs: []int64{6}, Exacts: []bool{true}}); err != nil {
		t.Fatal(err)
	}
	want := []string{"carmen", "pequeñas", "uno"}
	if got := e.sueltos(t, e.org.ID); !slices.Equal(got, want) {
		t.Fatalf("sueltos: %v, quiero %v", got, want)
	}
	rows, err := e.svc.Sueltos(e.ctx, []uuid.UUID{e.org.ID})
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range rows {
		if r.Name == "uno" && (r.Changes != 2 || !r.AsAgent || !slices.Equal(r.Projects, []string{"uno"})) || r.Name == "carmen" && r.AsAgent {
			t.Errorf("resumen: %+v", r)
		}
	}

	ana := autoria.Caller{Actor: authz.ActorOf(e.ana)}
	for name, tc := range map[string]struct {
		c      autoria.Caller
		org    uuid.UUID
		names  []string
		target uuid.UUID
	}{
		"quien no administra":            {autoria.Caller{Actor: authz.ActorOf(e.beto)}, e.org.ID, []string{"uno"}, e.beto.ID},
		"un agente":                      {autoria.Caller{Actor: authz.ActorOf(e.robot)}, e.org.ID, []string{"uno"}, e.robot.ID},
		"con token":                      {autoria.Caller{Actor: authz.ActorOf(e.ana).WithToken(authz.TokenScope{})}, e.org.ID, []string{"uno"}, e.ana.ID},
		"organización ajena":             {ana, other.ID, []string{"ajeno"}, e.ana.ID},
		"nombre de otra organización":    {ana, e.org.ID, []string{"uno", "ajeno"}, e.ana.ID},
		"autora de git":                  {ana, e.org.ID, []string{"uno", "autora de git"}, e.ana.ID},
		"agente del espejo":              {ana, e.org.ID, []string{"uno", "git-push"}, e.ana.ID},
		"solo en historia traída de git": {ana, e.org.ID, []string{"uno", "antiguo"}, e.ana.ID},
		"reservado":                      {ana, e.org.ID, []string{"jigd"}, e.ana.ID},
		"sin nombres":                    {ana, e.org.ID, []string{" "}, e.ana.ID},
		"a otra persona":                 {ana, e.org.ID, []string{"uno"}, e.beto.ID},
	} {
		var ae *autoria.Error
		if n, err := e.svc.LinkMany(e.ctx, tc.c, tc.org, tc.names, tc.target); !errors.As(err, &ae) || n != 0 {
			t.Errorf("%s debía rechazarse, dio %d %v", name, n, err)
		}
	}
	if got := e.sueltos(t, e.org.ID); !slices.Equal(got, want) {
		t.Fatalf("un rechazo no vincula nada: %v", got)
	}

	n, err := e.svc.LinkMany(e.ctx, ana, e.org.ID, []string{"Uno", "uno", "carmen", "pequeñas"}, e.robot.ID)
	if err != nil || n != 3 {
		t.Fatalf("lote: %d %v", n, err)
	}
	e.wantAuthor(t, 1, e.robot.ID, autoria.Nombre)
	e.wantAuthor(t, 3, e.robot.ID, autoria.Nombre)
	e.wantAuthor(t, 4, uuid.Nil, "")
	if got := e.sueltos(t, e.org.ID); len(got) != 0 {
		t.Errorf("lo vinculado ya no se ofrece: %v", got)
	}
	if got := e.sueltos(t, other.ID); !slices.Equal(got, []string{"ajeno", "uno"}) {
		t.Errorf("el vínculo es de una organización: %v", got)
	}
	if a := e.auditados(t, autoria.AuditNameLinked); a != 3 {
		t.Errorf("una entrada por vínculo: %d", a)
	}
	var ae *autoria.Error
	if _, err := e.svc.LinkMany(e.ctx, ana, e.org.ID, []string{"uno"}, e.ana.ID); !errors.As(err, &ae) {
		t.Errorf("uno ya vinculado no se pisa: %v", err)
	}

	if _, err := e.svc.Unlink(e.ctx, autoria.Caller{Actor: authz.ActorOf(e.beto)}, e.org.ID, []string{"uno", "carmen"}); !errors.As(err, &ae) {
		t.Errorf("quien no administra no quita: %v", err)
	}
	if _, err := e.svc.Unlink(e.ctx, ana, e.org.ID, []string{"uno", "no-existe"}); !errors.As(err, &ae) {
		t.Errorf("todos o ninguno: %v", err)
	}
	if n, err := e.svc.Unlink(e.ctx, ana, e.org.ID, []string{"uno", "carmen", "pequeñas"}); err != nil || n != 3 {
		t.Fatalf("quitar: %d %v", n, err)
	}
	if a := e.auditados(t, autoria.AuditNameUnlinked); a != 3 {
		t.Errorf("una entrada por vínculo quitado: %d", a)
	}
	e.wantAuthor(t, 1, uuid.Nil, "")
}

func TestLoteGrande(t *testing.T) {
	e := newEnv(t)
	e.sql(t, `INSERT INTO trunk_index (project_id, tx, parent, kind, agent, motive, task, folder, files, has_notes, landed_at)
		SELECT $1, g, g - 1, 'land', 'agente-' || (g % 800), 'm', '', '', 1, false, now() FROM generate_series(1, 4000) g`, e.proj.ID)
	names := e.sueltos(t, e.org.ID)
	if len(names) != 800 {
		t.Fatalf("sueltos: %d", len(names))
	}
	ana := autoria.Caller{Actor: authz.ActorOf(e.ana)}
	if n, err := e.svc.LinkMany(e.ctx, ana, e.org.ID, names, e.ana.ID); err != nil || n != 800 {
		t.Fatalf("lote: %d %v", n, err)
	}
	p, err := e.svc.Panel(e.ctx, e.ana)
	if err != nil || len(p.Vinculados) != 1 || len(p.Vinculados[0].Links) != 800 || len(p.Orgs[0].Sueltos) != 0 {
		t.Fatalf("panel: %d grupos %v", len(p.Vinculados), err)
	}
	if n, err := e.svc.Unlink(e.ctx, ana, e.org.ID, names); err != nil || n != 800 {
		t.Fatalf("quitar: %d %v", n, err)
	}
	var total int
	if err := e.pool.QueryRow(e.ctx, "SELECT count(*) FROM audit_events WHERE action LIKE 'authorship.%'").Scan(&total); err != nil || total != 1600 {
		t.Errorf("auditoría: %d %v", total, err)
	}
}

// El modo cloud: rol sin privilegios y RLS. Con el contexto de una organización no salen los nombres de otra, y el lote
// escribe los vínculos y la auditoría bajo la política.
func TestLoteBajoRLS(t *testing.T) {
	e := newEnv(t)
	other := e.otraOrg(t)
	e.land(t, 1, "uno", "")
	app := dbtest.CloudPool(t, e.pool)
	q := store.New(app)
	svc := &autoria.Service{Pool: app, Q: q, Authz: authz.New(q)}
	both := []uuid.UUID{e.org.ID, other.ID}
	rows, err := svc.Sueltos(rls.WithOrg(context.Background(), e.org.ID), both)
	if err != nil || len(rows) != 1 || rows[0].OrgID != e.org.ID || rows[0].Name != "uno" {
		t.Fatalf("aislado a acme: %+v %v", rows, err)
	}
	if rows, err = svc.Sueltos(context.Background(), both); err != nil || len(rows) != 0 {
		t.Fatalf("sin contexto no se ve nada: %+v %v", rows, err)
	}
	ctx := rls.Maintenance(context.Background(), "ajustes de la persona") // como /ajustes/autoria
	p, err := svc.Panel(ctx, e.ana)
	if err != nil || len(p.Orgs) != 1 || len(p.Orgs[0].Sueltos) != 1 {
		t.Fatalf("panel: %+v %v", p, err)
	}
	ana := autoria.Caller{Actor: authz.ActorOf(e.ana)}
	if n, err := svc.LinkMany(ctx, ana, e.org.ID, []string{"uno"}, e.ana.ID); err != nil || n != 1 {
		t.Fatalf("lote: %d %v", n, err)
	}
	if n, err := svc.Unlink(ctx, ana, e.org.ID, []string{"uno"}); err != nil || n != 1 {
		t.Fatalf("quitar: %d %v", n, err)
	}
	for _, action := range []string{autoria.AuditNameLinked, autoria.AuditNameUnlinked} {
		if a := e.auditados(t, action); a != 1 {
			t.Errorf("auditoría %s: %d", action, a)
		}
	}
}
