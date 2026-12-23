package api_test

import (
	"context"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/store"
)

// La ficha de un equipo dice a qué llega, pero no enseña un proyecto privado a quien no lo lee.
func TestLosProyectosDeUnEquipoSoloSiSeLeen(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	team, err := f.q.CreateTeam(ctx, store.CreateTeamParams{OrgID: f.org.ID, Slug: "revisores", Name: "Revisores"})
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []store.Project{f.pub, f.priv} {
		if err := f.q.SetProjectTeamRole(ctx, store.SetProjectTeamRoleParams{OrgID: f.org.ID, ProjectID: p.ID, TeamID: &team.ID, Role: "contributor", CreatedBy: &f.ana.ID}); err != nil {
			t.Fatal(err)
		}
	}
	for who, c := range map[string]struct {
		user store.User
		want int
	}{"ana, que lee el privado": {f.ana, 2}, "beto, que no": {f.beto, 1}} {
		code, o, _, _ := f.get("/api/v1/orgs/acme/teams/revisores", f.token(t, c.user, c.user, authz.OrgRead, authz.ProjectRead))
		got, _ := o["projects"].([]any)
		if code != 200 || len(got) != c.want {
			t.Errorf("%s: %d %v", who, code, o)
		}
	}
}

func TestLosEquiposDeUnaCuenta(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	for _, slug := range []string{"pagos", "web"} {
		team, err := f.q.CreateTeam(ctx, store.CreateTeamParams{OrgID: f.org.ID, Slug: slug, Name: slug})
		if err != nil {
			t.Fatal(err)
		}
		if slug == "pagos" {
			if err := f.q.AddTeamMember(ctx, store.AddTeamMemberParams{TeamID: team.ID, OrgID: f.org.ID, UserID: f.beto.ID}); err != nil {
				t.Fatal(err)
			}
		}
	}
	beto := f.token(t, f.beto, f.beto, authz.OrgRead)
	for query, want := range map[string]int{"": 2, "?member=@me": 1, "?member=beto": 1, "?member=ana": 0, "?member=nadie": 0} {
		code, o, arr, _ := f.get("/api/v1/orgs/acme/teams"+query, beto)
		if code != 200 || len(arr) != want {
			t.Errorf("%q: %d %v", query, code, o)
		}
	}
}
