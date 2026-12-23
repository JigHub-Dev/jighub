package web_test

import (
	"context"
	"net/http"
	"net/url"
	"testing"

	"jighub/internal/store"
)

// Ni la lista descargada, ni el cambio en bloque, ni sumar a varios se abren a quien es de otra organización.
func TestMiembrosEnBloqueDesdeOtraOrganizacion(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	ctx := context.Background()
	org := mustOrg(t, e)
	beto := e.addUser(t, "beto", "contributor", false)
	zoe := e.addUser(t, "zoe", "", false)
	other, err := e.q.CreateOrg(ctx, store.CreateOrgParams{Slug: "otra", Name: "Otra", Private: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: other.ID, UserID: zoe.ID, Role: "owner"}); err != nil {
		t.Fatal(err)
	}
	members := func() int { return e.cuenta(t, `SELECT count(*) FROM org_members WHERE org_id = $1`, org.ID) }
	before := members()

	e.cookie = e.loginAs(t, "zoe")
	base := "/orgs/" + org.Slug + "/miembros"
	expect(t, e.get(t, base+".csv"), http.StatusNotFound)
	expect(t, e.cpost(t, base+"/lote", url.Values{"accion": {"quitar"}, "seguro": {"si"}, "cuenta": {beto.ID.String()}}), http.StatusNotFound)
	expect(t, e.cpost(t, base+"/varios", url.Values{"usuarios": {"zoe"}, "rol": {"maintainer"}}), http.StatusNotFound)
	// Desde la suya no alcanza a la gente de la primera.
	expect(t, e.cpost(t, "/orgs/otra/miembros/lote", url.Values{"accion": {"rol:reader"}, "cuenta": {beto.ID.String()}}), http.StatusSeeOther)
	if members() != before || e.cuenta(t, `SELECT count(*) FROM org_members WHERE user_id = $1 AND role = 'contributor'`, beto.ID) != 1 {
		t.Fatal("cambió algo de la otra organización")
	}
}
