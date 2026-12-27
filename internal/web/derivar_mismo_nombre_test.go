package web_test

import (
	"context"
	"net/url"
	"slices"
	"strings"
	"testing"

	"jighub/internal/store"
)

// Derivar a otra organización sin cambiar el nombre: la dirección es la pedida y en jig la copia lleva otro.
func TestDerivarConElMismoNombreEnOtraOrganizacion(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	ctx := context.Background()
	equipo := mustOrg(t, e)
	origin, err := e.q.GetProject(ctx, store.GetProjectParams{OrgID: equipo.ID, Slug: "jig"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.q.SetProjectVisibility(ctx, store.SetProjectVisibilityParams{ID: origin.ID, Visibility: "public"}); err != nil {
		t.Fatal(err)
	}
	acme, err := e.q.UpsertOrg(ctx, store.UpsertOrgParams{Slug: "acme", Name: "Acme"})
	if err != nil {
		t.Fatal(err)
	}
	ana, err := e.q.GetUserByHandle(ctx, "ana")
	if err != nil {
		t.Fatal(err)
	}
	if err := e.q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: acme.ID, UserID: ana.ID, Role: "maintainer"}); err != nil {
		t.Fatal(err)
	}
	w := e.cpost(t, "/equipo/jig/derivar", url.Values{"org": {"acme"}, "nombre": {"jig"}})
	if w.Code != 303 || w.Header().Get("Location") != "/acme/jig/primeros-pasos" {
		t.Fatalf("derivar: %d %s", w.Code, w.Header().Get("Location"))
	}
	d, err := e.q.GetProject(ctx, store.GetProjectParams{OrgID: acme.ID, Slug: "jig"})
	if err != nil || !strings.HasPrefix(d.JigdProject, "jig-") || !slices.Equal(lastJigd.copies, []string{d.JigdProject}) {
		t.Fatalf("derivado: %+v %v %v", d, lastJigd.copies, err)
	}
}
