package web_test

import (
	"context"
	"slices"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/store"
)

// El perfil ya no lee todos los proyectos que ve quien mira, solo los que tocan a la cuenta. Las reglas tienen que ser las
// mismas: si la cuenta dejó algo en todos, el resultado es el de VisibleProjects, para cada quien; y lo que no toca no sale.
func TestPerfilSoloSusProyectosConLasMismasReglas(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.login(t)
	az := authz.New(e.q)
	eq, _ := e.q.GetOrgBySlug(ctx, "equipo")

	autora := e.addUser(t, "autora", "", false)
	miembro := e.addUser(t, "miembro", "contributor", false)
	duena := e.addUser(t, "duena", "owner", false)
	conRol := e.addUser(t, "conrol", "", false)
	deEquipo := e.addUser(t, "deequipo", "contributor", false)
	fuera := e.addUser(t, "fuera", "", false)

	project := func(slug, visibility string) uuid.UUID {
		p, err := e.q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: eq.ID, Slug: slug, Name: slug, JigdProject: "equipo-" + slug, Visibility: visibility})
		if err != nil {
			t.Fatal(err)
		}
		return p.ID
	}
	project("abierto", "public")
	project("interno", "internal")
	project("cerrado", "private")
	conPermiso := project("con-permiso", "private")
	delEquipo := project("del-equipo", "private")
	ajeno := project("sin-actividad", "public")

	e.sql(t, `INSERT INTO project_roles (org_id, project_id, user_id, role) VALUES ($1, $2, $3, 'reader')`, eq.ID, conPermiso, conRol.ID)
	team, err := e.q.CreateTeam(ctx, store.CreateTeamParams{OrgID: eq.ID, Slug: "lectores", Name: "Lectores"})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.q.AddTeamMember(ctx, store.AddTeamMemberParams{TeamID: team.ID, OrgID: eq.ID, UserID: deEquipo.ID}); err != nil {
		t.Fatal(err)
	}
	e.sql(t, `INSERT INTO project_roles (org_id, project_id, team_id, role) VALUES ($1, $2, $3, 'reader')`, eq.ID, delEquipo, team.ID)

	// Actividad de la autora en todos menos uno: una parte como destacados, otra como cambios suyos y otra en una lista.
	e.sql(t, `INSERT INTO stars (user_id, project_id) SELECT $1, id FROM projects WHERE id <> $2 AND slug IN ('abierto', 'jig')`, autora.ID, ajeno)
	e.sql(t, `INSERT INTO change_authorship (project_id, tx, author_id, source) SELECT id, 1, $1, 'jighub' FROM projects WHERE slug IN ('interno', 'cerrado')`, autora.ID)
	e.sql(t, `WITH l AS (INSERT INTO project_lists (user_id, slug, name) VALUES ($1, 'mis', 'Mis') RETURNING id)
		INSERT INTO project_list_items (list_id, project_id) SELECT l.id, p.id FROM l, projects p WHERE p.slug IN ('con-permiso', 'del-equipo')`, autora.ID)

	of := store.ListProjectsVisibleWithActivityParams{AccountID: autora.ID, Home: autora.Handle, Family: []uuid.UUID{autora.ID}, Handles: []string{autora.Handle}}
	slugs := func(ps []store.Project) []string {
		var out []string
		for _, p := range ps {
			if p.ID != ajeno {
				out = append(out, p.Slug)
			}
		}
		slices.Sort(out)
		return out
	}
	for name, actor := range map[string]authz.Actor{
		"anónimo": authz.Anonymous(), "fuera": authz.ActorOf(fuera), "miembro": authz.ActorOf(miembro), "dueña": authz.ActorOf(duena),
		"con rol": authz.ActorOf(conRol), "de equipo": authz.ActorOf(deEquipo), "la autora": authz.ActorOf(autora),
	} {
		all, err := az.VisibleProjects(ctx, actor)
		if err != nil {
			t.Fatal(err)
		}
		got, err := az.VisibleWithActivity(ctx, actor, of)
		if err != nil {
			t.Fatal(err)
		}
		if slices.ContainsFunc(got, func(p store.Project) bool { return p.ID == ajeno }) {
			t.Errorf("%s: sale un proyecto sin actividad de la cuenta", name)
		}
		if want := slugs(all); !slices.Equal(slugs(got), want) {
			t.Errorf("%s: el perfil ve %v y la lista entera %v", name, slugs(got), want)
		}
	}
}
