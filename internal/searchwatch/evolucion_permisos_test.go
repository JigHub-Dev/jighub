package searchwatch

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/authz"
	"jighub/internal/dbtest"
	"jighub/internal/diferido"
	"jighub/internal/rls"
	"jighub/internal/store"
)

func TestElCSVDeLaEvolucionNoLlevaFormulas(t *testing.T) {
	for _, c := range []struct{ project, want string }{
		{"acme/web", "\nacme/web,"},
		{"=1+1/web", "\n'=1+1/web,"},
		{"+acme/web", "\n'+acme/web,"},
		{"-acme/web", "\n'-acme/web,"},
		{"@acme/web", "\n'@acme/web,"},
	} {
		var b strings.Builder
		e := Evolution{Series: []Series{{Project: c.project, Points: []Count{{Tx: 1}}}}}
		if err := e.CSV(&b); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(b.String(), c.want) {
			t.Errorf("%q: %q", c.project, b.String())
		}
	}
}

// Quién ve qué de una evolución ya anotada, y que los topes recortan también sin pasar por note.
func TestLaEvolucionSoloEnsenaLoQueSeLeeHoy(t *testing.T) {
	pool := dbtest.Pool(t)
	ctx := rls.Maintenance(context.Background(), "prueba: evolución entre organizaciones")
	q := store.New(pool)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	org, err := q.UpsertOrg(ctx, store.UpsertOrgParams{Slug: "equipo", Name: "Equipo"})
	must(err)
	project := func(slug string) store.Project {
		t.Helper()
		p, err := q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: slug, Name: slug, JigdProject: slug, Visibility: "private"})
		must(err)
		return p
	}
	a, b := project("a"), project("secreto")
	account := func(handle string) store.User {
		t.Helper()
		u, err := q.CreateUser(ctx, store.CreateUserParams{Handle: handle, DisplayName: handle})
		must(err)
		must(q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: org.ID, UserID: u.ID, Role: "owner"}))
		return u
	}
	ana, bob := account("ana"), account("bob")
	token := func(name string, projects []uuid.UUID, perms ...authz.Action) *authz.TokenScope {
		t.Helper()
		list := make([]string, len(perms))
		for i, p := range perms {
			list[i] = string(p)
		}
		row, err := q.CreateToken(ctx, store.CreateTokenParams{UserID: ana.ID, Name: name, Prefix: name, TokenHash: []byte(name),
			Permissions: list, ProjectIds: projects, CreatedBy: &ana.ID,
			ExpiresAt: pgtype.Timestamptz{Time: time.Now().Add(time.Hour), Valid: true}})
		must(err)
		scope := diferido.ScopeOf(row)
		return &scope
	}
	onlyA := token("solo-a", []uuid.UUID{a.ID}, authz.ProjectRead, authz.UserCommunity)
	noRead := token("sin-leer", nil, authz.UserCommunity)

	svc := New(pool, q, nil)
	save := func(query string) uuid.UUID {
		t.Helper()
		x, err := svc.Add(ctx, ana.ID, Search{Query: query})
		must(err)
		for i, p := range []store.Project{a, b} {
			_, err := pool.Exec(ctx, `INSERT INTO code_search_counts (search_id, project_id, tx, lines, files) VALUES ($1, $2, 1, $3, 1)`,
				x.ID, p.ID, 10+i)
			must(err)
		}
		return x.ID
	}
	wide, narrow := save("antigua"), save("proyecto:equipo/a antigua")

	check := func(name string, user store.User, scope *authz.TokenScope, id uuid.UUID, want []string, wantErr error) {
		t.Helper()
		actor := authz.ActorOf(user)
		if scope != nil {
			actor = actor.WithToken(*scope)
		}
		e, err := svc.For(scope).Evolution(ctx, actor, user.ID, id)
		if !errors.Is(err, wantErr) {
			t.Errorf("%s: error %v, se esperaba %v", name, err, wantErr)
			return
		}
		var got []string
		for _, s := range e.Series {
			got = append(got, s.Project)
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s: %v, se esperaba %v", name, got, want)
		}
		var csv strings.Builder
		must(e.CSV(&csv))
		// «secreto» tiene 11 líneas y equipo/a, 10: sin leerlo no sale ni su nombre ni su cifra, tampoco sumada.
		if !slices.Contains(want, "equipo/secreto") && (strings.Contains(csv.String()+e.Summary(), "secreto") ||
			strings.Contains(e.Summary(), "11") || strings.Contains(e.Summary(), "21")) {
			t.Errorf("%s: se ve lo que no se lee: %q %q", name, csv.String(), e.Summary())
		}
	}
	both := []string{"equipo/a", "equipo/secreto"}
	for _, c := range []struct {
		name  string
		user  store.User
		scope *authz.TokenScope
		id    uuid.UUID
		want  []string
		err   error
	}{
		{"sesión", ana, nil, wide, both, nil},
		{"otra cuenta que lee lo mismo", bob, nil, wide, nil, ErrNotFound},
		{"token de un proyecto, búsqueda global", ana, onlyA, wide, nil, ErrNotFound},
		{"token de un proyecto, búsqueda ceñida", ana, onlyA, narrow, []string{"equipo/a"}, nil},
		{"token sin leer proyectos", ana, noRead, wide, nil, nil},
	} {
		check(c.name, c.user, c.scope, c.id, c.want, c.err)
	}
	for _, c := range []struct {
		name string
		do   func() error
	}{
		{"meta de otra cuenta", func() error { return svc.SetGoal(ctx, bob.ID, wide, new(int)) }},
		{"muestra de otra cuenta", func() error { _, err := svc.Sample(ctx, authz.ActorOf(bob), bob.ID, narrow, 0); return err }},
		{"meta con un token que no la alcanza", func() error { return svc.For(onlyA).SetGoal(ctx, ana.ID, wide, new(int)) }},
	} {
		if err := c.do(); !errors.Is(err, ErrNotFound) {
			t.Errorf("%s: %v", c.name, err)
		}
	}

	_, err = pool.Exec(ctx, `DELETE FROM org_members WHERE user_id = $1`, ana.ID)
	must(err)
	check("tras perder el acceso", ana, nil, wide, nil, nil)

	points := func(id uuid.UUID, p store.Project) (n, oldest int) {
		t.Helper()
		must(pool.QueryRow(ctx, `SELECT count(*), coalesce(min(tx), 0) FROM code_search_counts WHERE search_id = $1 AND project_id = $2`,
			id, p.ID).Scan(&n, &oldest))
		return
	}
	_, err = pool.Exec(ctx, `INSERT INTO code_search_counts (search_id, project_id, tx, lines, files)
		SELECT $1, $2, g, 1, 1 FROM generate_series(2, $3::int + 9) g`, wide, a.ID, maxPoints)
	must(err)
	must(svc.trim(ctx, rls.WithOrg(ctx, org.ID), wide, a.ID))
	if n, oldest := points(wide, a); n != maxPoints || oldest != 10 {
		t.Errorf("tope por proyecto: %d puntos desde @%d", n, oldest)
	}

	for _, c := range []struct {
		name, del string
		id        uuid.UUID
	}{
		{"borrar el proyecto", `DELETE FROM projects WHERE id = $1`, b.ID},
		{"borrar la búsqueda", `DELETE FROM code_searches WHERE id = $1`, narrow},
		{"borrar la cuenta que guardó", `DELETE FROM code_searches WHERE user_id = $1`, ana.ID},
	} {
		_, err := pool.Exec(ctx, c.del, c.id)
		must(err)
		var left int
		must(pool.QueryRow(ctx, `SELECT count(*) FROM code_search_counts WHERE project_id = $1 OR search_id = $1`, c.id).Scan(&left))
		if left != 0 {
			t.Errorf("%s: quedan %d recuentos", c.name, left)
		}
	}
	if n, _ := points(wide, a); n != 0 {
		t.Errorf("sin búsquedas de la cuenta quedan %d puntos", n)
	}
}
