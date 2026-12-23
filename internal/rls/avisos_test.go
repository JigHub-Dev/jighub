package rls_test

import (
	"context"
	"slices"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/dbtest"
	"jighub/internal/store"
)

// El traspaso de un proyecto no se atasca con el aviso de un filtro encendido con un token que alcanzaba otros proyectos de la
// organización de antes: el alcance se queda en los de la nueva.
func TestElTraspasoRecortaElAlcanceDelAviso(t *testing.T) {
	pool := dbtest.Pool(t)
	ctx := context.Background()
	q := store.New(pool)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	org := func(slug string) uuid.UUID {
		t.Helper()
		o, err := q.UpsertOrg(ctx, store.UpsertOrgParams{Slug: slug, Name: slug})
		must(err)
		return o.ID
	}
	from, to := org("origen"), org("destino")
	project := func(slug string) uuid.UUID {
		t.Helper()
		p, err := q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: from, Slug: slug, Name: slug, JigdProject: slug, Visibility: "private"})
		must(err)
		return p.ID
	}
	moved, stays := project("se-va"), project("se-queda")
	var filter uuid.UUID
	must(pool.QueryRow(ctx, `INSERT INTO issue_filters (project_id, name, search) VALUES ($1, 'Abiertos', 'is:open') RETURNING id`, moved).Scan(&filter))
	var people []uuid.UUID
	for handle, scope := range map[string][]uuid.UUID{"ana": {moved, stays}, "beto": {stays}} {
		u, err := q.CreateUser(ctx, store.CreateUserParams{Handle: handle, DisplayName: handle})
		must(err)
		people = append(people, u.ID)
		_, err = pool.Exec(ctx, `INSERT INTO issue_filter_alerts (filter_id, project_id, user_id, token_kind, token_ref, token_projects)
			VALUES ($1, $2, $3, 'pat', $4, $5)`, filter, moved, u.ID, uuid.New(), scope)
		must(err)
	}

	_, err := pool.Exec(ctx, `SELECT jighub_traspasar_proyecto($1, $2, $3, $4)`, moved, from, to, people[0])
	must(err)
	for _, u := range people {
		var projects []uuid.UUID
		var owner uuid.UUID
		must(pool.QueryRow(ctx, `SELECT org_id, token_projects FROM issue_filter_alerts WHERE user_id = $1`, u).Scan(&owner, &projects))
		if owner != to || !slices.Equal(projects, []uuid.UUID{moved}) {
			t.Errorf("tras el traspaso: organización %v, proyectos %v", owner, projects)
		}
	}
}
