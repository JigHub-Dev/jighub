package proposals_test

import (
	"slices"
	"strings"
	"testing"

	"jighub/internal/approvals"
	"jighub/internal/authz"
	"jighub/internal/jigd"
	"jighub/internal/proposals"
	"jighub/internal/store"
)

// Aplicar varias sugiere una versión nueva: lo que se vio, pidió o aprobó de la anterior no la cubre.
func TestSugerenciasJuntasNoHeredanLoAnterior(t *testing.T) {
	ctx, svc, p, fj, ana, carmen, pool := newEnv(t)
	setRole(t, store.New(pool), p, carmen, "maintainer")
	pr, err := svc.Create(ctx, p, ana, readme("zona"))
	if err != nil {
		t.Fatal(err)
	}
	seen := pr.Rev
	juntas := func(rev int, app, zona string) []proposals.Suggestion {
		return []proposals.Suggestion{
			{Path: "README.md", At: uint64(rev), Line: 1, Original: "# app", Lines: []string{app}, By: "mara"},
			{Path: "README.md", At: uint64(rev), Line: 2, Original: "zona", Lines: []string{zona}, By: "luis"},
		}
	}
	next, err := svc.ApplySuggestion(ctx, p, carmen, pr.Number, seen, juntas(seen, "# App", "mejor")...)
	if err != nil || next.Rev != seen+1 {
		t.Fatalf("una sola versión para las dos: %+v %v", next, err)
	}
	if _, err := svc.Merge(ctx, p, "/equipo/app", carmen, pr.Number, seen); err == nil || len(fj.lands) != 0 {
		t.Fatalf("«Unir» sobre la versión que se vio antes no une la nueva: %v", err)
	}
	// Retenida por una zona: mientras no se decida no admite versiones, así la aprobación es solo de lo que se envió.
	fj.holdBy = "A1"
	if res, err := svc.Merge(ctx, p, "/equipo/app", carmen, pr.Number, next.Rev); err != nil || !res.Pending {
		t.Fatalf("unir con zona: %+v %v", res, err)
	}
	if _, err := svc.ApplySuggestion(ctx, p, carmen, pr.Number, next.Rev, juntas(next.Rev, "# APP", "otra")...); err == nil {
		t.Fatal("con una aprobación pendiente no se aplican sugerencias")
	}
}

// Sobre el tronco: un solo land, que una zona retiene como a cualquier otro, y quien sugirió o aplicó no puede aprobarlo.
func TestSugerenciasJuntasSobreElTronco(t *testing.T) {
	ctx, svc, p, fj, _, carmen, pool := newEnv(t)
	q := store.New(pool)
	setRole(t, q, p, carmen, "maintainer")
	var people []store.User
	for _, handle := range []string{"mara", "luis", "eva"} {
		u, err := q.CreateUser(ctx, store.CreateUserParams{Handle: handle, DisplayName: handle})
		if err != nil {
			t.Fatal(err)
		}
		setRole(t, q, p, u, "maintainer")
		people = append(people, u)
	}
	fj.holdBy = "A2"
	out, err := svc.ApplySuggestionToChange(ctx, p, carmen,
		proposals.Suggestion{Path: "README.md", At: 1, Line: 1, Original: "# app", Lines: []string{"# App"}, By: "mara"},
		proposals.Suggestion{Path: "main.go", At: 1, Line: 1, Original: "package main", Lines: []string{"package app"}, By: "luis"})
	if err != nil || out.Tx != 0 || out.Approval != "A2" {
		t.Fatalf("la zona lo retiene con una aprobación nueva: %+v %v", out, err)
	}
	in := fj.lastLand
	if len(fj.lands) != 1 || len(in.Files) != 2 || in.Author != "" || in.Human != "carmen" || in.Agent != "carmen" {
		t.Fatalf("un land con los dos archivos, sin atribuirlo a una sola: %+v", in)
	}
	if got := approvals.Editors(in.Motive); !slices.Equal(got, []string{"mara", "luis"}) || !strings.HasPrefix(in.Motive, "Aplica 2 sugerencias en 2 archivos ") {
		t.Fatalf("el motivo nombra a quienes sugirieron: %v %q", got, in.Motive)
	}
	rule := approvals.Service{Q: q, Authz: authz.New(q)}
	held := jigd.Approval{ID: "A2", State: "pending", Agent: in.Agent, Motive: in.Motive}
	for i, own := range []bool{true, true, false} {
		st, err := rule.Standing(ctx, p, authz.ActorOf(people[i]), held)
		if err != nil || st.Own != own {
			t.Errorf("%s: parte %v (%v), se esperaba %v", people[i].Handle, st.Own, err, own)
		}
	}
}
