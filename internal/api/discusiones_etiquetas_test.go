package api_test

import (
	"context"
	"net/http"
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/labels"
	"jighub/internal/store"
)

// Etiquetas en las discusiones por la API: las pone quien puede etiquetar issues, y ni el filtro ni el recuento de usos dejan
// deducir una discusión oculta.
func TestAPIEtiquetasDeDiscusion(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	cs := conv.New(f.pool, f.q)
	cs.Register(conv.Kind{Name: "discussion", Label: "discusión", Subscribable: true,
		Ref: func(k string) string { return "#" + k }, Path: func(k string) string { return "/discusiones/" + k }})
	l := labels.New(f.q, cs)
	f.a.SetIssues(api.IssueTools{Issues: issues.New(f.pool, f.q, cs, l), Conv: cs, Labels: l})
	svc := f.withCommunity()
	if err := f.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: f.org.ID, ProjectID: f.pub.ID, UserID: &f.ana.ID, Role: "maintainer"}); err != nil {
		t.Fatal(err)
	}
	for _, title := range []string{"La primera", "La segunda"} {
		if _, err := svc.OpenDiscussion(ctx, community.NewDiscussion{Project: f.pub, Author: f.ana, Category: "general", Title: title, IsMaintainer: true}); err != nil {
			t.Fatal(err)
		}
	}
	const base = "/api/v1/projects/acme/abierto/discussions"
	maint := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectLand, authz.ProjectSettings)
	triage := f.token(t, f.beto, f.beto, authz.ProjectRead, authz.ProjectLand)
	reader := f.token(t, f.beto, f.beto, authz.ProjectRead, authz.ProjectComment)

	if code, _, _ := f.send("PUT", base+"/1/labels/bug", "", ""); code != http.StatusUnauthorized {
		t.Fatalf("sin token: %d", code)
	}
	if code, obj, _ := f.send("PUT", base+"/1/labels/bug", reader, ""); code != http.StatusForbidden {
		t.Fatalf("comentar no basta para etiquetar: %d %v", code, obj)
	}
	if code, obj, _ := f.send("PUT", base+"/1/labels/no-existe", triage, ""); code != http.StatusNotFound {
		t.Fatalf("etiqueta desconocida: %d %v", code, obj)
	}
	for range 2 { // idempotente
		if code, obj, _ := f.send("PUT", base+"/1/labels/bug", triage, ""); code != http.StatusNoContent {
			t.Fatalf("poner: %d %v", code, obj)
		}
	}
	code, obj, _ := f.send("GET", base+"/1", reader, "")
	if got, _ := obj["labels"].([]any); code != 200 || len(got) != 1 || got[0].(map[string]any)["name"] != "bug" {
		t.Fatalf("la ficha trae la etiqueta: %d %v", code, obj)
	}
	code, obj, _ = f.send("GET", base+"/2", reader, "")
	if got, listed := obj["labels"].([]any); code != 200 || !listed || len(got) != 0 {
		t.Fatalf("sin etiquetas, una lista vacía: %d %v", code, obj)
	}
	count := func(query, token string) int {
		code, obj, data := f.send("GET", base+query, token, "")
		if code != 200 {
			t.Fatalf("%s: %d %v", query, code, obj)
		}
		return len(data)
	}
	if n := count("?label=BUG", reader); n != 1 {
		t.Fatalf("filtrar: %d", n)
	}
	if n := count("?label=nada", reader); n != 0 {
		t.Fatalf("una etiqueta que no existe no deja pasar nada: %d", n)
	}

	if _, err := f.pool.Exec(ctx, `UPDATE discussions SET hidden = true WHERE project_id = $1 AND number = 1`, f.pub.ID); err != nil {
		t.Fatal(err)
	}
	if n := count("?label=bug", reader); n != 0 {
		t.Errorf("el filtro cuenta una oculta: %d", n)
	}
	if n := count("?label=bug", maint); n != 1 {
		t.Errorf("quien modera la ve: %d", n)
	}
	all, err := l.Effective(ctx, conv.Project{ID: f.pub.ID, OrgID: f.org.ID, OrgSlug: "acme", Slug: "abierto"})
	if err != nil {
		t.Fatal(err)
	}
	for _, x := range all {
		if x.Name == "bug" && x.Uses != 0 {
			t.Errorf("el recuento de usos delata una oculta: %d", x.Uses)
		}
	}
	if code, _, _ := f.send("DELETE", base+"/1/labels/bug", triage, ""); code != http.StatusNotFound {
		t.Errorf("una oculta no existe para quien no modera: %d", code)
	}
	if code, _, _ := f.send("DELETE", base+"/1/labels/bug", maint, ""); code != http.StatusNoContent {
		t.Errorf("quitar: %d", code)
	}
	if n := count("?label=bug", maint); n != 0 {
		t.Errorf("quitada: %d", n)
	}
}
