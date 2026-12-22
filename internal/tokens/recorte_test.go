package tokens_test

import (
	"context"
	"testing"

	"jighub/internal/store"
)

// Ataque: sumar a alguien, sin pedírselo, a proyectos ajenos para que al recortar su token queden fuera los propios nuevos. El
// orden del recorte sale de `joined`: lo que creó (0), lo que aceptó (1) y por último donde la sumaron (2).
func TestElRecorteDelTokenPrefiereLoPropio(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	project := func(slug string) (store.Organization, store.Project) {
		org, err := e.q.CreateOrg(ctx, store.CreateOrgParams{Slug: slug, Name: slug})
		must(err)
		p, err := e.q.CreateProject(ctx, store.CreateProjectParams{OrgID: org.ID, Slug: slug, Name: slug, JigdProject: slug, Visibility: "private"})
		must(err)
		return org, p
	}
	// Primero la suman (es lo más antiguo), después acepta una invitación y al final crea lo suyo.
	added, _ := project("ajena")
	must(e.q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: added.ID, UserID: e.person.ID, Role: "owner"}))
	accepted, _ := project("aceptada")
	_, err := e.pool.Exec(ctx, `INSERT INTO org_invitations (org_id, role, token_hash, expires_at, used_at, used_by)
		VALUES ($1, 'contributor', 'x', now() + interval '1 day', now(), $2)`, accepted.ID, e.person.ID)
	must(err)
	must(e.q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: accepted.ID, UserID: e.person.ID, Role: "owner"}))
	own, _ := project("propia")
	must(e.q.AddOrgOrigin(ctx, store.AddOrgOriginParams{OrganizationID: own.ID, CreatedBy: e.person.ID, Personal: false}))
	must(e.q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: own.ID, UserID: e.person.ID, Role: "owner"}))

	rows, err := e.q.ProjectsOfOwn(ctx, e.person.ID)
	must(err)
	got := map[string]int32{}
	for _, r := range rows {
		got[r.JigdProject] = r.Joined
	}
	for name, want := range map[string]int32{"propia": 0, "aceptada": 1, "ajena": 2} {
		if got[name] != want {
			t.Errorf("%s: grupo %d, se esperaba %d", name, got[name], want)
		}
	}
}
