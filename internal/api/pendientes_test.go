package api_test

import (
	"context"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/store"
)

// Lo nuevo de una discusión oculta solo sale a quien modera, como la discusión misma.
func TestAPILoNuevoDeDiscusiones(t *testing.T) {
	f := setup(t)
	f.withIssues()
	svc := f.withCommunity()
	ctx := context.Background()
	d, err := svc.OpenDiscussion(ctx, community.NewDiscussion{Project: f.pub, Author: f.beto, Category: "general", Title: "De beto"})
	if err != nil {
		t.Fatal(err)
	}
	const base = "/api/v1/projects/acme/abierto"
	maint := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectComment, authz.ProjectSettings)
	reader := f.token(t, f.beto, f.beto, authz.ProjectRead, authz.ProjectComment)
	for _, u := range []store.User{f.ana, f.beto} {
		if err := f.q.MarkConvVisit(ctx, store.MarkConvVisitParams{UserID: u.ID, ProjectID: f.pub.ID, SubjectKind: "discussion", SubjectKey: "1"}); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: f.org.ID, ProjectID: f.pub.ID, UserID: &f.ana.ID, Role: "maintainer"}); err != nil {
		t.Fatal(err)
	}
	for _, tok := range []string{maint, reader} {
		if code, obj, _ := f.send("POST", base+"/discussions/1/comments", tok, `{"body":"una respuesta"}`); code != 201 {
			t.Fatalf("responder: %d %v", code, obj)
		}
	}
	unseen := func(tok string) int {
		t.Helper()
		code, obj, _ := f.send("GET", base+"/unseen", tok, "")
		if code != 200 {
			t.Fatalf("lo nuevo: %d %v", code, obj)
		}
		list, _ := obj["conversations"].([]any)
		return len(list)
	}
	if m, r := unseen(maint), unseen(reader); m != 1 || r != 1 {
		t.Fatalf("a la vista, sale a los dos: %d %d", m, r)
	}
	if _, err := f.pool.Exec(ctx, `UPDATE discussions SET hidden = true WHERE id = $1`, d.ID); err != nil {
		t.Fatal(err)
	}
	if m, r := unseen(maint), unseen(reader); m != 1 || r != 0 {
		t.Fatalf("oculta, solo sale a quien modera: %d %d", m, r)
	}
}
