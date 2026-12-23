package web_test

import (
	"context"
	"net/http"
	"net/url"
	"testing"

	"jighub/internal/boards"
	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/labels"
)

// La regla «al proponer» mueve el issue al abrirse una propuesta con `fixes`, pero solo si quien la abre podría cerrarlo
// (docs/TABLEROS.md, «Automatización»).
func TestReglaDeTableroAlProponer(t *testing.T) {
	m := newModEnv(t)
	ctx := context.Background()
	org, err := m.q.GetOrgBySlug(ctx, "equipo")
	if err != nil {
		t.Fatal(err)
	}
	ana, err := m.q.GetUserByHandle(ctx, "ana")
	if err != nil {
		t.Fatal(err)
	}
	pool := m.pool(t)
	c := conv.New(pool, m.q)
	lab := labels.New(m.q, c)
	iss := issues.New(pool, m.q, c, lab)
	svc := boards.New(pool, m.q, iss, lab)
	actor := conv.User(ana.ID, ana.Handle)
	i, err := iss.Create(ctx, conv.Project{ID: m.proj.ID, OrgID: org.ID, OrgSlug: "equipo", Slug: "jig"}, actor, issues.CreateInput{Title: "Falta la guía"})
	if err != nil {
		t.Fatal(err)
	}
	b, err := svc.Create(ctx, org.ID, actor, boards.BoardInput{Title: "Plan"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.AddIssue(ctx, b, m.proj.ID, i.Number, actor); err != nil {
		t.Fatal(err)
	}
	estado := func() string {
		t.Helper()
		d, err := svc.Load(ctx, b, nil)
		if err != nil {
			t.Fatal(err)
		}
		f, ok := d.FieldByName("Estado")
		if !ok || len(d.Items) != 1 {
			t.Fatalf("tablero: %+v", d.Items)
		}
		o, _ := f.Option(d.Items[0].Values[f.ID].OptionID)
		return o.Name
	}
	d, err := svc.Load(ctx, b, nil)
	if err != nil {
		t.Fatal(err)
	}
	f, _ := d.FieldByName("Estado")
	if err := svc.SetRule(ctx, b, boards.TriggerProposed, f.ID, f.Options[1].ID); err != nil {
		t.Fatal(err)
	}
	propose := func(who *env, file string) {
		t.Helper()
		w := who.postForm(t, "/equipo/jig/propuestas", url.Values{"titulo": {"La guía"}, "descripcion": {"fixes #1"}, "modo": {"archivo"}, "ruta": {file, "", ""}, "contenido": {"# Guía\n", "", ""}})
		expect(t, w, http.StatusSeeOther)
	}
	propose(m.other, "docs/de-fuera.md") // beto no puede cerrar issues de este proyecto
	if got := estado(); got != "Por hacer" {
		t.Fatalf("una propuesta de fuera no mueve el issue: %q", got)
	}
	propose(m.owner, "docs/de-casa.md")
	if got := estado(); got != "En curso" {
		t.Fatalf("la de quien puede cerrarlo sí: %q", got)
	}
}
