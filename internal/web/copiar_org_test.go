package web_test

import (
	"context"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"jighub/internal/store"
)

var configChangeID = regexp.MustCompile(`name="cambio" value="([^"]+)"`)

// Comparar y copiar la configuración entre dos organizaciones de ana; lo que afloja no se copia y quien no es dueña de las
// dos no ve ni copia (internal/copiarorg).
func TestCopiarLaConfiguracionEntreOrganizaciones(t *testing.T) {
	e := newSubEnv(t) // ana, dueña de «equipo»
	ctx := context.Background()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	ana := mustUser(t, e.env, "ana")
	e.cookie = e.loginAs(t, "ana") // recién confirmada
	src := mustOrg(t, e.env)
	dst, err := e.q.CreateOrg(ctx, store.CreateOrgParams{Slug: "filial", Name: "Filial"})
	must(err)
	other, err := e.q.CreateOrg(ctx, store.CreateOrgParams{Slug: "ajena", Name: "Ajena", Private: true})
	must(err)
	carla, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "carla", DisplayName: "Carla"})
	must(err)
	must(e.q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: dst.ID, UserID: ana.ID, Role: "owner"}))
	must(e.q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: other.ID, UserID: carla.ID, Role: "owner"}))
	must(e.q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: src.ID, UserID: carla.ID, Role: "maintainer"}))

	_, err = e.q.UpsertOrgMemberPrivileges(ctx, store.UpsertOrgMemberPrivilegesParams{OrgID: src.ID, OwnersCreateProjects: true, MaxVisibility: "private", UpdatedBy: &ana.ID})
	must(err)
	_, err = e.q.UpsertOrgMemberPrivileges(ctx, store.UpsertOrgMemberPrivilegesParams{OrgID: dst.ID, OwnersCreateTeams: true, UpdatedBy: &ana.ID})
	must(err)
	team, err := e.q.CreateTeam(ctx, store.CreateTeamParams{OrgID: src.ID, Slug: "nucleo", Name: "Núcleo", Description: "Los de siempre"})
	must(err)
	must(e.q.AddTeamMember(ctx, store.AddTeamMemberParams{TeamID: team.ID, OrgID: src.ID, UserID: ana.ID}))
	_, err = e.q.CreateCustomRole(ctx, store.CreateCustomRoleParams{OrgID: src.ID, Name: "Revisora", BaseRole: "reader", Permissions: []string{"project.land"}, CreatedBy: &ana.ID})
	must(err)

	untouched := func() {
		t.Helper()
		for _, org := range []store.Organization{dst, other} {
			teams, err := e.q.ListTeams(ctx, org.ID)
			must(err)
			roles, err := e.q.ListCustomRoles(ctx, org.ID)
			must(err)
			if len(teams) != 0 || len(roles) != 0 {
				t.Fatalf("%s cambió: %d equipos, %d roles", org.Slug, len(teams), len(roles))
			}
		}
	}

	page := expect(t, e.get(t, "/orgs/filial/copiar-configuracion?desde=equipo"), 200,
		"Solo los dueños crean proyectos", "Equipo «nucleo»", "Rol «Revisora»", "Copiar lo marcado a filial", "Aflojaría")
	form := url.Values{"desde": {"equipo"}}
	for _, m := range configChangeID.FindAllStringSubmatch(page, -1) {
		form.Add("cambio", m[1]) // también los que no se pueden: el servidor no los aplica
	}
	if len(form["cambio"]) < 5 {
		t.Fatalf("faltan cambios: %v", form["cambio"])
	}

	// Carla: mantenedora de «equipo» y dueña de «ajena». Ni ve ni copia.
	anaCookie := e.cookie
	e.cookie = e.loginAs(t, "carla")
	for _, from := range []string{"equipo", "noexiste"} {
		b := expect(t, e.get(t, "/orgs/ajena/copiar-configuracion?desde="+from), http.StatusNotFound, "no eres quien la tiene como dueña")
		if strings.Contains(b, "Revisora") || strings.Contains(b, "nucleo") {
			t.Fatalf("carla ve lo ajeno: %.400s", b)
		}
	}
	expect(t, e.cpost(t, "/orgs/ajena/copiar-configuracion", form), http.StatusNotFound)
	expect(t, e.get(t, "/orgs/equipo/copiar-configuracion?desde=ajena"), http.StatusNotFound)
	expect(t, e.cpost(t, "/orgs/filial/copiar-configuracion", form), http.StatusNotFound)
	untouched()

	// Sin confirmar quién es, tampoco. A una cuenta sin ninguna forma de confirmar no se le pide nada: se le da una.
	e.sql(t, `INSERT INTO user_totp (user_id, secret_sealed, confirmed_at) SELECT id, '\x00', now() FROM users WHERE handle = 'ana' ON CONFLICT DO NOTHING`)
	e.cookie = e.sesionSinConfirmar(t, "ana")
	e.cpost(t, "/orgs/filial/copiar-configuracion", form)
	untouched()

	e.cookie = anaCookie
	expect(t, e.cpost(t, "/orgs/filial/copiar-configuracion", form), 200, "Copiado")
	p, err := e.q.GetOrgMemberPrivileges(ctx, dst.ID)
	must(err)
	if !p.OwnersCreateProjects || p.MaxVisibility != "private" {
		t.Errorf("no se copió lo que endurece: %+v", p)
	}
	if !p.OwnersCreateTeams {
		t.Errorf("se aflojó un privilegio: %+v", p)
	}
	teams, err := e.q.ListTeams(ctx, dst.ID)
	must(err)
	if len(teams) != 1 || teams[0].Slug != "nucleo" || teams[0].Members != 0 {
		t.Errorf("el equipo tiene que llegar vacío: %+v", teams)
	}
	roles, err := e.q.ListCustomRoles(ctx, dst.ID)
	must(err)
	if len(roles) != 1 || roles[0].Name != "Revisora" || roles[0].Holders != 0 {
		t.Errorf("rol: %+v", roles)
	}
}
