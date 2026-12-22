package web_test

import (
	"context"
	"net/http"
	"net/url"
	"testing"

	"jighub/internal/store"
)

func TestFusionarEtiquetasDesdeLaWeb(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	ctx := context.Background()
	const base = "/equipo/jig/etiquetas"
	org, _ := e.q.GetOrgBySlug(ctx, "equipo")
	p, err := e.q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: "jig"})
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"fallo", "defecto"} {
		expect(t, e.postForm(t, base, url.Values{"nombre": {name}, "color": {"dc2626"}}), http.StatusSeeOther)
	}
	id := map[string]string{}
	mine, err := e.q.ListProjectLabels(ctx, &p.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range mine {
		id[l.Name] = l.ID.String()
		if l.Name == "fallo" {
			if _, err := e.q.ApplyLabel(ctx, store.ApplyLabelParams{LabelID: l.ID, ProjectID: p.ID, SubjectKind: "issue", SubjectKey: "1", AppliedBy: "ana"}); err != nil {
				t.Fatal(err)
			}
		}
	}
	page := base + "/" + id["fallo"] + "/fusionar"
	expect(t, e.get(t, base), 200, "Fusionar en otra")
	expect(t, e.get(t, page), 200, "Ver qué cambia", "defecto")
	expect(t, e.get(t, page+"?en="+id["defecto"]), 200, "1 issue cambia", "desaparece", "No se puede deshacer", `name="usos" value="1"`)

	// Sin la casilla o con un recuento viejo no se hace.
	expect(t, e.postForm(t, page, url.Values{"en": {id["defecto"]}, "usos": {"1"}}), http.StatusUnprocessableEntity, "marca la casilla")
	expect(t, e.postForm(t, page, url.Values{"en": {id["defecto"]}, "usos": {"0"}, "confirmo": {"1"}}), http.StatusConflict, "los usos cambiaron")

	// Sin rol en el proyecto ni se ve ni se hace.
	beto, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "beto", DisplayName: "Beto"})
	if err != nil {
		t.Fatal(err)
	}
	ana := e.cookie
	e.sessionFor(t, beto.ID)
	if w := e.get(t, page); w.Code == http.StatusOK {
		t.Fatal("sin rol no se ve la fusión")
	}
	e.postForm(t, page, url.Values{"en": {id["defecto"]}, "usos": {"1"}, "confirmo": {"1"}})
	e.postForm(t, base+"/de-la-organizacion", nil)
	e.cookie = ana
	if after, _ := e.q.ListProjectLabels(ctx, &p.ID); len(after) != 2 {
		t.Fatalf("sin rol no se cambia nada: %d", len(after))
	}

	expect(t, e.postForm(t, page, url.Values{"en": {id["defecto"]}, "usos": {"1"}, "confirmo": {"1"}}), http.StatusSeeOther)
	after, _ := e.q.ListProjectLabels(ctx, &p.ID)
	if len(after) != 1 || after[0].Name != "defecto" {
		t.Fatalf("quedaron: %+v", after)
	}

	// Las que faltan del juego de la organización.
	expect(t, e.cpost(t, "/orgs/equipo/proyectos-nuevos", url.Values{"etiquetas": {"docs, 0891b2, Textos"}}), http.StatusSeeOther)
	expect(t, e.get(t, base), 200, "Añadir las que faltan", "docs")
	expect(t, e.postForm(t, base+"/de-la-organizacion", nil), http.StatusSeeOther)
	if after, _ = e.q.ListProjectLabels(ctx, &p.ID); len(after) != 2 {
		t.Fatalf("no se añadió: %+v", after)
	}
}
