package tokens_test

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/store"
	"jighub/internal/tokens"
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

// Quien entró por SSO, por el directorio, por un alta de la administración o aceptando una invitación, y quien marcó el
// proyecto con una estrella, no está en el grupo «la sumaron»: a esos proyectos no los desplaza uno ajeno. Una invitación a un
// proyecto no vale por los demás de su organización, ni un enlace SCIM sin el dominio verificado.
func TestElRecorteDelTokenDistingueComoLlegoCadaQuien(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	exec := func(query string, args ...any) {
		t.Helper()
		_, err := e.pool.Exec(ctx, query, args...)
		must(err)
	}
	// Una organización por camino, con la persona sumada como dueña y un proyecto privado.
	sumada := func(slug string) (store.Organization, store.Project) {
		org, err := e.q.CreateOrg(ctx, store.CreateOrgParams{Slug: slug, Name: slug})
		must(err)
		p, err := e.q.CreateProject(ctx, store.CreateProjectParams{OrgID: org.ID, Slug: slug, Name: slug, JigdProject: slug, Visibility: "private"})
		must(err)
		must(e.q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: org.ID, UserID: e.person.ID, Role: "owner"}))
		return org, p
	}

	byName, _ := sumada("por-nombre")
	exec(`INSERT INTO org_member_invites (org_id, user_id, role, expires_at, closed_at, outcome)
		VALUES ($1, $2, 'owner', now() + interval '1 day', now(), 'accepted')`, byName.ID, e.person.ID)

	oneProject, invited := sumada("un-proyecto")
	_, err := e.q.CreateProject(ctx, store.CreateProjectParams{OrgID: oneProject.ID, Slug: "otro-de-ella", Name: "Otro", JigdProject: "otro-de-ella", Visibility: "private"})
	must(err)
	exec(`INSERT INTO org_member_invites (org_id, project_id, user_id, role, expires_at, closed_at, outcome)
		VALUES ($1, $2, $3, 'contributor', now() + interval '1 day', now(), 'accepted')`, oneProject.ID, invited.ID, e.person.ID)

	sso, _ := sumada("con-sso")
	var conn string
	must(e.pool.QueryRow(ctx, `INSERT INTO sso_connections (org_id, issuer, client_id, client_secret_sealed)
		VALUES ($1, 'https://idp.example.test', 'c', '\x00') RETURNING id::text`, sso.ID).Scan(&conn))
	exec(`INSERT INTO identities (user_id, provider, subject) VALUES ($1, 'sso:' || $2::text, 's')`, e.person.ID, conn)

	directory, _ := sumada("directorio")
	exec(`INSERT INTO scim_resources (org_id, kind, user_id, user_name, scim_created) VALUES ($1, 'user', $2, 'ana', true)`, directory.ID, e.person.ID)

	unverified, _ := sumada("sin-dominio")
	exec(`INSERT INTO scim_resources (org_id, kind, user_id, user_name) VALUES ($1, 'user', $2, 'ana')`, unverified.ID, e.person.ID)

	byAdmin, _ := sumada("por-la-administracion")
	must(e.q.MarkOrgMemberByAdmin(ctx, store.MarkOrgMemberByAdminParams{OrgID: byAdmin.ID, UserID: e.person.ID}))

	_, granted := sumada("rol-de-la-administracion")
	must(e.q.SetInstanceAdmin(ctx, store.SetInstanceAdminParams{ID: e.other.ID, IsInstanceAdmin: true}))
	must(e.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: granted.OrgID, ProjectID: granted.ID, UserID: &e.person.ID, Role: "contributor", CreatedBy: &e.other.ID}))

	_, starred := sumada("con-estrella")
	exec(`INSERT INTO stars (user_id, project_id) VALUES ($1, $2)`, e.person.ID, starred.ID)

	sumada("sin-nada")

	rows, err := e.q.ProjectsOfOwn(ctx, e.person.ID)
	must(err)
	got := map[string]int32{}
	for _, r := range rows {
		got[r.JigdProject] = r.Joined
	}
	for name, want := range map[string]int32{
		"por-nombre": 1, "un-proyecto": 1, "otro-de-ella": 2, "con-sso": 1, "directorio": 1, "sin-dominio": 2,
		"por-la-administracion": 1, "rol-de-la-administracion": 1, "con-estrella": 1, "sin-nada": 2,
	} {
		if got[name] != want {
			t.Errorf("%s: grupo %d, se esperaba %d", name, got[name], want)
		}
	}
}

// Con más proyectos de los que caben en un token, el que la cuenta acaba de crear va dentro del primero que se le da.
func TestElRecorteDejaDentroLoRecienCreado(t *testing.T) {
	x := newXEnv(t)
	ctx := context.Background()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(x.q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: x.org.ID, UserID: x.person.ID, Role: "owner"}))
	for i := range 250 {
		slug := fmt.Sprintf("un-proyecto-de-nombre-bastante-largo-%03d", i)
		_, err := x.q.CreateProject(ctx, store.CreateProjectParams{OrgID: x.org.ID, Slug: slug, Name: slug, JigdProject: slug, Visibility: "private"})
		must(err)
	}
	_, err := x.pool.Exec(ctx, "UPDATE projects SET created_at = now() - interval '3 days'")
	must(err)
	_, err = x.q.CreateProject(ctx, store.CreateProjectParams{OrgID: x.org.ID, Slug: "recien", Name: "recien", JigdProject: "recien", Visibility: "private", CreatedBy: &x.person.ID})
	must(err)

	resp, oe := x.exchange(x.pat(t, x.person, x.person, []authz.Action{authz.ProjectRead}), nil)
	if oe != nil {
		t.Fatal(oe)
	}
	got := " " + x.verify(t, resp.AccessToken).Scope + " "
	if len(resp.AccessToken) > tokens.MaxTokenBytes || !strings.Contains(got, " project:recien:read ") {
		t.Fatalf("%d bytes, sin lo recién creado", len(resp.AccessToken))
	}
	if strings.Count(got, "project:un-proyecto") == 250 {
		t.Fatal("la prueba no llena el token: no recortó nada")
	}
}
