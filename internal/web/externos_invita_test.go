package web_test

import (
	"context"
	"net/http"
	"net/url"
	"testing"

	"jighub/internal/store"
)

// En la nube, «Pasar a miembro» no mete a nadie por su cuenta: queda invitado hasta que acepte.
func TestNubePasarAMiembroInvita(t *testing.T) {
	e := newCloudEnv(t)
	e.login(t)
	e.activarTOTP(t)
	ctx := context.Background()
	fuera := e.addUser(t, "carla", "", false)
	org := mustOrg(t, e)
	p, err := e.q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: "jig"})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: org.ID, ProjectID: p.ID, UserID: &fuera.ID, Role: "contributor"}); err != nil {
		t.Fatal(err)
	}
	expect(t, e.cpost(t, "/orgs/equipo/externos/"+fuera.ID.String()+"/miembro", url.Values{"rol": {"reader"}}), http.StatusSeeOther)
	if n := e.cuenta(t, `SELECT count(*) FROM org_members WHERE user_id = $1`, fuera.ID); n != 0 {
		t.Fatalf("quedó de miembro sin aceptar: %d", n)
	}
	if n := e.cuenta(t, `SELECT count(*) FROM org_member_invites WHERE user_id = $1`, fuera.ID); n != 1 {
		t.Fatalf("invitaciones: %d", n)
	}
}
