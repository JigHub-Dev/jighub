package caducidad_test

import (
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/authz"
	"jighub/internal/fecha"
	"jighub/internal/store"
)

// Un acceso con fecha avisa antes a la persona y a quien la puso, una sola vez, y no al caducar.
func TestAvisoDeAccesoQueCaduca(t *testing.T) {
	e := setup(t)
	p, err := e.q.CreateProject(e.ctx, store.CreateProjectParams{OrgID: e.org.ID, Slug: "web", Name: "Web", JigdProject: "web", Visibility: "private"})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.q.SetProjectUserRole(e.ctx, store.SetProjectUserRoleParams{OrgID: e.org.ID, ProjectID: p.ID, UserID: &e.ana.ID, Role: "contributor"}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.q.SetProjectRoleChain(e.ctx, store.SetProjectRoleChainParams{Project: p.ID, Member: e.ana.ID, Role: "contributor",
		ExpiresAt: pgtype.Timestamptz{Time: time.Now().Add(30 * day), Valid: true}, SetBy: &e.carmen.ID}); err != nil {
		t.Fatal(err)
	}
	e.run(0, 0)
	e.run(25*day, 2)
	e.run(25*day, 0)
	hrefs := map[string]string{}
	for _, n := range e.notices() {
		hrefs[n.Handle] = n.Href
	}
	// A ella se le manda donde se pide la renovación; a quien puso la fecha, donde se cambia.
	if len(hrefs) != 2 || hrefs["ana"] != "/equipo/web/pedir-acceso" || hrefs["carmen"] != "/equipo/web/ajustes/acceso" {
		t.Fatalf("avisos: %+v", e.notices())
	}
	e.run(31*day, 0)
}

// El aviso dice la fecha y la hora exactas, y a qué rol se vuelve si hay uno.
func TestAvisoDeAccesoDiceHoraYRolAlQueVuelve(t *testing.T) {
	e := setup(t)
	p, err := e.q.CreateProject(e.ctx, store.CreateProjectParams{OrgID: e.org.ID, Slug: "web", Name: "Web", JigdProject: "web", Visibility: "private"})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.q.SetProjectUserRole(e.ctx, store.SetProjectUserRoleParams{OrgID: e.org.ID, ProjectID: p.ID, UserID: &e.ana.ID, Role: "maintainer"}); err != nil {
		t.Fatal(err)
	}
	// Las 00:00 UTC del día siguiente al elegido: se escriben como las 24:00 del elegido.
	until := time.Now().UTC().Add(30 * day).Truncate(day)
	back := "reader"
	if _, err := e.q.SetProjectRoleChain(e.ctx, store.SetProjectRoleChainParams{Project: p.ID, Member: e.ana.ID, Role: "maintainer",
		ExpiresAt: pgtype.Timestamptz{Time: until, Valid: true}, SetBy: &e.carmen.ID, FallbackRole: &back}); err != nil {
		t.Fatal(err)
	}
	e.run(25*day, 2)
	var all []string
	rows, err := e.pool.Query(e.ctx, "SELECT title || ' ' || body FROM notifications WHERE kind = 'caducidad'")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var line string
		if err := rows.Scan(&line); err != nil {
			t.Fatal(err)
		}
		all = append(all, line)
	}
	when := fecha.Limite(until)
	if len(all) != 2 || !strings.Contains(when, "a las 24:00 UTC") {
		t.Fatalf("avisos: %q (%q)", all, when)
	}
	for _, line := range all {
		if !strings.Contains(line, when) || !strings.Contains(line, authz.RoleReader.Label()) {
			t.Errorf("faltan la hora o el rol al que vuelve: %q", line)
		}
	}
}
