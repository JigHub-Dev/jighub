package tokens_test

// Ataque: con «comentar» (lo tiene cualquiera en un proyecto público) pedir `note` a jigd, para abrir reparos `review-concern`
// que bloquean o cerrar los ajenos con `resolve:<id>`.

import (
	"context"
	"strings"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/store"
	"jighub/internal/tokens"
)

func TestNadieRecibeNotas(t *testing.T) {
	x := newXEnv(t)
	if _, err := x.q.CreateProject(context.Background(), store.CreateProjectParams{OrgID: x.org.ID, Slug: "plaza", Name: "plaza", JigdProject: "plaza", Visibility: "public"}); err != nil {
		t.Fatal(err)
	}
	perms := []authz.Action{authz.ProjectRead, authz.ProjectComment, authz.ProjectLand, authz.ProjectApprove}
	raw := x.pat(t, x.person, x.person, perms)
	for _, asked := range []string{"", "project:plaza:read", "project:abierto:read"} {
		resp, oe := x.exchange(raw, func(r *tokens.ExchangeRequest) { r.Scope = asked })
		if oe != nil {
			t.Fatalf("%q: %v", asked, oe)
		}
		if s := x.verify(t, resp.AccessToken).Scope; strings.Contains(s, ":note") {
			t.Errorf("%q lleva note: %s", asked, s)
		}
	}
	for _, bad := range []string{"project:plaza:note", "project:plaza:read project:plaza:note", "project:abierto:note", "all:note"} {
		if _, oe := x.exchange(raw, func(r *tokens.ExchangeRequest) { r.Scope = bad }); oe == nil || oe.Code != "invalid_scope" {
			t.Errorf("%q debería ser invalid_scope: %v", bad, oe)
		}
	}
}
