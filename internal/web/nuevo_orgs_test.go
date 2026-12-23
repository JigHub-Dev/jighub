package web_test

import (
	"context"
	"strings"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/onboarding"
	"jighub/internal/store"
)

// Crear solo ofrece las organizaciones de la cuenta en las que puede hacerlo, también a quien administra la instalación.
func TestNuevoSoloOfreceLasOrganizacionesPropias(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	ctx := context.Background()
	svc, err := onboarding.New(e.pl, fakeJigd(t, t.TempDir()), authz.New(e.q), make([]byte, 32), onboarding.Settings{WorkDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	e.srv.SetOnboarding(svc)
	ana, err := e.q.GetUserByHandle(ctx, "ana")
	if err != nil {
		t.Fatal(err)
	}
	for slug, role := range map[string]string{"ajena": "", "tambien": "maintainer", "apenas": "contributor"} {
		org, err := e.q.CreateOrg(ctx, store.CreateOrgParams{Slug: slug, Name: slug})
		if err != nil {
			t.Fatal(err)
		}
		if role == "" {
			continue
		}
		if err := e.q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: org.ID, UserID: ana.ID, Role: role}); err != nil {
			t.Fatal(err)
		}
	}
	// Sin ninguna plantilla la página no llega a pintar el selector de organización.
	p, err := e.q.CreateProject(ctx, store.CreateProjectParams{OrgID: mustOrg(t, e).ID, Slug: "molde", Name: "Molde", JigdProject: "molde", Visibility: "public"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.pl.Exec(ctx, `INSERT INTO project_templates (project_id, marked_by) VALUES ($1, $2)`, p.ID, ana.ID); err != nil {
		t.Fatal(err)
	}
	for _, admin := range []bool{false, true} {
		if _, err := e.pl.Exec(ctx, `UPDATE users SET is_instance_admin = $2 WHERE id = $1`, ana.ID, admin); err != nil {
			t.Fatal(err)
		}
		for _, path := range []string{"/nuevo", "/nuevo/plantilla"} {
			b := body(e.get(t, path))
			mustContain(t, path, b, `value="equipo"`, `value="tambien"`)
			// Quien administra la instalación crea en cualquiera de las suyas, con el rol que tenga; en las ajenas no.
			nunca := []string{`value="ajena"`}
			if !admin {
				nunca = append(nunca, `value="apenas"`)
			}
			for _, no := range nunca {
				if strings.Contains(b, no) {
					t.Errorf("%s con admin=%v ofrece %s", path, admin, no)
				}
			}
		}
	}
}
