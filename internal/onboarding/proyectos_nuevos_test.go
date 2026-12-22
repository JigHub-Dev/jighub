package onboarding_test

import (
	"testing"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/labels"
	"jighub/internal/onboarding"
	"jighub/internal/secciones"
	"jighub/internal/store"
)

func TestAltasConLosAjustesDeLaOrganizacion(t *testing.T) {
	e := newEnv(t)
	// Sin ajuste, no decir la visibilidad sigue siendo un error.
	if _, err := e.svc.Create(e.ctx, e.caller(e.owner), onboarding.NewProject{Org: e.org, Name: "mudo"}); accounts.KindOf(err) != accounts.KindInvalid {
		t.Fatalf("sin ajuste: %v", err)
	}
	molde := e.plantilla("molde", authz.VisPrivate)
	if _, err := e.q.CreateLabel(e.ctx, store.CreateLabelParams{OrgID: e.org.ID, ProjectID: &molde.ID, Name: "Bug", Color: "112233"}); err != nil {
		t.Fatal(err)
	}
	acc := accounts.New(e.svc.Pool, e.svc.Authz)
	if err := acc.SetNewProjectDefaults(e.ctx, e.caller(e.owner), e.org, accounts.NewProjectDefaults{Visibility: authz.VisPublic,
		Labels: []labels.Input{{Name: "bug", Color: "445566"}, {Name: "propia", Color: "778899"}}}); err != nil {
		t.Fatal(err)
	}

	p, err := e.svc.Create(e.ctx, e.caller(e.owner), onboarding.NewProject{Org: e.org, Name: "callado", Initial: onboarding.Initial{Readme: true}})
	if err != nil || p.Visibility != authz.VisPublic {
		t.Fatalf("sin decir nada vale la de la organización: %q %v", p.Visibility, err)
	}
	if p = e.proyecto("dicho", authz.VisPrivate); p.Visibility != authz.VisPrivate {
		t.Fatalf("lo dicho manda: %q", p.Visibility)
	}

	// Desde una plantilla privada nunca sale más visible que ella, y su etiqueta gana a la homónima del juego.
	res, err := e.desde(e.owner, e.org, "acme/molde", "copia", "")
	if err != nil || res.Project.Visibility != authz.VisPrivate {
		t.Fatalf("de una plantilla privada: %q %v", res.Project.Visibility, err)
	}
	list, err := e.q.ListProjectLabels(e.ctx, &res.Project.ID)
	if err != nil {
		t.Fatal(err)
	}
	colors := map[string]string{}
	for _, l := range list {
		colors[l.Name] = l.Color
	}
	if len(colors) != 2 || colors["Bug"] != "112233" || colors["propia"] != "778899" {
		t.Fatalf("etiquetas: %v", colors)
	}
}

// Desde una plantilla queda apagado lo que apague ella o la organización; con la plantilla no viaja contenido de secciones.
func TestSeccionesDeUnaPlantillaYDeLaOrganizacion(t *testing.T) {
	e := newEnv(t)
	molde := e.plantilla("molde", authz.VisPrivate)
	if _, err := e.q.SetProjectSections(e.ctx, store.SetProjectSectionsParams{ID: molde.ID, IssuesOff: true, DiscussionsOn: true}); err != nil {
		t.Fatal(err)
	}
	acc := accounts.New(e.svc.Pool, e.svc.Authz)
	if err := acc.SetNewProjectDefaults(e.ctx, e.caller(e.owner), e.org, accounts.NewProjectDefaults{
		SectionsOff: []secciones.Section{secciones.Wiki, secciones.Discussions}}); err != nil {
		t.Fatal(err)
	}
	res, err := e.desde(e.owner, e.org, "acme/molde", "copia", "")
	if err != nil {
		t.Fatal(err)
	}
	if p := res.Project; !p.IssuesOff || !p.WikiOff || p.DiscussionsOn {
		t.Fatalf("issues_off=%v wiki_off=%v discussions_on=%v", p.IssuesOff, p.WikiOff, p.DiscussionsOn)
	}
}
