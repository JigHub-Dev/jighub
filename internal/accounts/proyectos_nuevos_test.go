package accounts_test

import (
	"context"
	"slices"
	"testing"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/labels"
	"jighub/internal/secciones"
)

func TestAjustesDeProyectosNuevos(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	in := accounts.NewProjectDefaults{Visibility: authz.VisPublic, Labels: []labels.Input{{Name: "fallo", Color: "dc2626"}}}

	// Solo una persona que administra la organización, con su sesión.
	wantKind(t, e.svc.SetNewProjectDefaults(ctx, e.caller(e.maint), e.org, in), accounts.KindForbidden, "un mantenedor no los cambia")
	wantKind(t, e.svc.SetNewProjectDefaults(ctx, e.caller(e.outsider), e.org, in), accounts.KindForbidden, "alguien de fuera tampoco")
	withToken := e.caller(e.owner)
	withToken.Actor = withToken.Actor.WithToken(authz.TokenScope{Permissions: map[authz.Action]bool{authz.OrgRead: true, authz.ProjectAccess: true}})
	wantKind(t, e.svc.SetNewProjectDefaults(ctx, withToken, e.org, in), accounts.KindForbidden, "un token tampoco")
	wantKind(t, e.svc.SetNewProjectDefaults(ctx, e.caller(e.owner), e.org, accounts.NewProjectDefaults{Visibility: "secreto"}), accounts.KindInvalid, "visibilidad que no existe")
	wantKind(t, e.svc.SetNewProjectDefaults(ctx, e.caller(e.owner), e.org, accounts.NewProjectDefaults{Labels: []labels.Input{{Name: "a", Color: "rojo"}}}), accounts.KindInvalid, "color que no es")

	// Sin ajuste no se propone nada.
	if v, err := accounts.DefaultVisibility(ctx, e.q, e.org); err != nil || v != "" {
		t.Fatalf("sin ajuste: %q %v", v, err)
	}
	if err := e.svc.SetNewProjectDefaults(ctx, e.caller(e.owner), e.org, in); err != nil {
		t.Fatal(err)
	}
	if n := e.count(t, "SELECT count(*) FROM audit_events WHERE action = 'org.new_projects.changed'"); n != 1 {
		t.Fatalf("auditoría: %d", n)
	}
	if v, err := accounts.DefaultVisibility(ctx, e.q, e.org); err != nil || v != authz.VisPublic {
		t.Fatalf("propuesta: %q %v", v, err)
	}

	// Las reglas y la organización privada rebajan lo que ya estaba guardado, y no dejan guardar lo que no admiten.
	if err := e.svc.SetOrgRules(ctx, e.caller(e.owner), e.org, accounts.OrgRulesInput{MaxVisibility: authz.VisInternal}); err != nil {
		t.Fatal(err)
	}
	if v, err := accounts.DefaultVisibility(ctx, e.q, e.org); err != nil || v != authz.VisInternal {
		t.Fatalf("bajo las reglas: %q %v", v, err)
	}
	wantKind(t, e.svc.SetNewProjectDefaults(ctx, e.caller(e.owner), e.org, in), accounts.KindInvalid, "pública con tope interno")
	private := e.org
	private.Private = true
	if v, err := accounts.DefaultVisibility(ctx, e.q, private); err != nil || v == authz.VisPublic {
		t.Fatalf("organización privada: %q %v", v, err)
	}
}

func TestJuegoDeEtiquetasDeUnProyectoNuevo(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	set, err := labels.ParseSet("fallo, dc2626, Algo roto, o casi\n\nbug, #445566\n")
	if err != nil || len(set) != 2 || set[0].Description != "Algo roto, o casi" || set[1].Color != "445566" {
		t.Fatalf("lectura: %+v %v", set, err)
	}
	for _, mal := range []string{"a, zzz", "a\nA", ", dc2626", "con \"comillas\""} {
		if _, err := labels.ParseSet(mal); err == nil {
			t.Errorf("%q debía fallar", mal)
		}
	}
	if err := e.svc.SetNewProjectDefaults(ctx, e.caller(e.owner), e.org, accounts.NewProjectDefaults{Labels: set}); err != nil {
		t.Fatal(err)
	}
	p, err := e.svc.CreateProject(ctx, e.alta(e.maint), e.org, "nuevo", "Nuevo", "", "nuevo", authz.VisPrivate)
	if err != nil {
		t.Fatal(err)
	}
	svc := labels.New(e.q, conv.New(e.pool, e.q))
	names := func(project conv.Project) map[string]bool {
		list, err := svc.Effective(ctx, project)
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]bool{}
		for _, l := range list {
			out[l.Name] = true
		}
		return out
	}
	got := names(conv.Project{ID: p.ID, OrgID: p.OrgID, OrgSlug: e.org.Slug, Slug: p.Slug})
	if len(got) != 2 || !got["fallo"] || !got["bug"] {
		t.Fatalf("el nuevo no tiene solo el juego de la organización: %v", got)
	}
	// El que ya existía sigue como antes.
	old := names(conv.Project{ID: e.proj.ID, OrgID: e.proj.OrgID, OrgSlug: e.org.Slug, Slug: e.proj.Slug})
	if len(old) != len(labels.Default) || old["fallo"] {
		t.Fatalf("el de antes cambió: %v", old)
	}
}

func TestSeccionesApagadasDeUnProyectoNuevo(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	in := accounts.NewProjectDefaults{SectionsOff: []secciones.Section{secciones.Discussions, secciones.Wiki, secciones.Wiki}}

	wantKind(t, e.svc.SetNewProjectDefaults(ctx, e.caller(e.maint), e.org, in), accounts.KindForbidden, "un mantenedor no los cambia")
	wantKind(t, e.svc.SetNewProjectDefaults(ctx, e.caller(e.owner), e.org, accounts.NewProjectDefaults{SectionsOff: []secciones.Section{"codigo"}}), accounts.KindInvalid, "sección que no existe")
	if err := e.svc.SetNewProjectDefaults(ctx, e.caller(e.owner), e.org, in); err != nil {
		t.Fatal(err)
	}
	d, err := accounts.NewProjectDefaultsOfOrg(ctx, e.q, e.org.ID)
	if err != nil || !slices.Equal(d.SectionsOff, []secciones.Section{secciones.Wiki, secciones.Discussions}) {
		t.Fatalf("en orden y sin repetir: %v %v", d.SectionsOff, err)
	}

	p, err := e.svc.CreateProject(ctx, e.alta(e.maint), e.org, "nuevo", "Nuevo", "", "nuevo", authz.VisPrivate)
	if err != nil {
		t.Fatal(err)
	}
	if p.IssuesOff || !p.WikiOff || p.DiscussionsOn {
		t.Fatalf("el alta ya devuelve cómo nació: issues_off=%v wiki_off=%v discussions_on=%v", p.IssuesOff, p.WikiOff, p.DiscussionsOn)
	}
	// El que ya existía no cambia, y quien administra el nuevo puede encenderlas.
	if old, err := e.q.GetProjectByID(ctx, e.proj.ID); err != nil || old.WikiOff || !old.DiscussionsOn {
		t.Fatalf("el de antes cambió: %+v %v", old, err)
	}
	if p, err = e.svc.SetProjectSections(ctx, e.caller(e.owner), p, true, true, true); err != nil || p.WikiOff || !p.DiscussionsOn {
		t.Fatalf("no se encienden: %v", err)
	}
}
