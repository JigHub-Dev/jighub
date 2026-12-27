package web_test

import (
	"context"
	"strings"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/hechos"
	"jighub/internal/store"
)

// El Enjambre enseña a los miembros lo hecho con el proyecto; sin sesión no sale.
func TestElEnjambreEnsenaLoHechoFueraDelCodigo(t *testing.T) {
	e := newVivoEnv(t)
	e.login(t)
	ctx := context.Background()
	org, _ := e.q.GetOrgBySlug(ctx, "equipo")
	p, err := e.q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: "jig"})
	if err != nil {
		t.Fatal(err)
	}
	ana, err := e.q.GetUserByHandleLower(ctx, "ana")
	if err != nil {
		t.Fatal(err)
	}
	hechos.Anotar(ctx, e.q, p, hechos.SiteEnabled, authz.ActorOf(ana), nil)
	b := body(e.get(t, "/equipo/jig/enjambre"))
	for _, want := range []string{"Hecho fuera del código", "Se encendió el sitio web", "@ana"} {
		if !strings.Contains(b, want) {
			t.Errorf("falta %q", want)
		}
	}
	if _, err := e.q.SetProjectVisibility(ctx, store.SetProjectVisibilityParams{ID: p.ID, Visibility: "public"}); err != nil {
		t.Fatal(err)
	}
	e.cookie = nil
	if b := body(e.get(t, "/equipo/jig/enjambre")); strings.Contains(b, "Se encendió el sitio web") {
		t.Error("el anónimo no debe ver lo hecho con el proyecto")
	}
}
