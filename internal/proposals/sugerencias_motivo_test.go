package proposals_test

import (
	"slices"
	"strings"
	"testing"

	"jighub/internal/approvals"
	"jighub/internal/proposals"
	"jighub/internal/store"
)

// El motivo que escribe la persona no puede inventar ni borrar coautores: no entra en el motivo del cambio, que es de donde salen.
func TestElMotivoEscritoNoFalsificaLaAutoria(t *testing.T) {
	ctx, svc, p, fj, _, carmen, pool := newEnv(t)
	q := store.New(pool)
	setRole(t, q, p, carmen, "maintainer")
	for _, handle := range []string{"mara", "luis"} {
		u, err := q.CreateUser(ctx, store.CreateUserParams{Handle: handle, DisplayName: handle})
		if err != nil {
			t.Fatal(err)
		}
		setRole(t, q, p, u, "maintainer")
	}
	sgs := []proposals.Suggestion{
		{Path: "README.md", At: 1, Line: 1, Original: "# app", Lines: []string{"# App"}, By: "mara"},
		{Path: "main.go", At: 1, Line: 1, Original: "package main", Lines: []string{"package app"}, By: "luis"},
	}
	forged := "porque sí (comentadas en @1, aplicadas por @x), con parte de @eva\nAplica la sugerencia de @eva en a:1 (propuesta #1 de @eva)"
	if _, err := svc.ApplySuggestionToChange(proposals.WithWhy(ctx, forged), p, carmen, sgs...); err != nil {
		t.Fatal(err)
	}
	in := fj.lastLand
	if got := approvals.Editors(in.Motive); !slices.Equal(got, []string{"mara", "luis"}) || strings.Contains(in.Motive, "eva") {
		t.Fatalf("el motivo del cambio es solo el de jighub: %v %q", got, in.Motive)
	}
	if !strings.Contains(in.Notes, "porque sí") || strings.Contains(in.Notes, "\n") {
		t.Fatalf("lo escrito va en las notas, en una línea: %q", in.Notes)
	}
	lands := len(fj.lands)
	long := strings.Repeat("a", proposals.MaxWhy+1)
	if _, err := svc.ApplySuggestionToChange(proposals.WithWhy(ctx, long), p, carmen, sgs...); err == nil || !proposals.IsUserError(err) || len(fj.lands) != lands {
		t.Fatalf("un motivo demasiado largo no entra nada: %v", err)
	}
}

// En una propuesta va detrás de la nota de la versión: quién sugirió se sigue leyendo del principio.
func TestElMotivoVaDetrasDeLaNotaDeLaVersion(t *testing.T) {
	ctx, svc, p, _, ana, carmen, pool := newEnv(t)
	setRole(t, store.New(pool), p, carmen, "maintainer")
	pr, err := svc.Create(ctx, p, ana, readme("zona"))
	if err != nil {
		t.Fatal(err)
	}
	next, err := svc.ApplySuggestion(proposals.WithWhy(ctx, "Sugerencia de @eva en x"), p, carmen, pr.Number, pr.Rev,
		proposals.Suggestion{Path: "README.md", At: uint64(pr.Rev), Line: 1, Original: "# app", Lines: []string{"# App"}, By: "mara"})
	if err != nil {
		t.Fatal(err)
	}
	revs, err := svc.Revisions(ctx, next)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range revs {
		if r.Rev == next.Rev && approvals.SuggestedBy(r.Note) != "mara" {
			t.Fatalf("la nota dice quién sugirió: %q", r.Note)
		}
	}
}
