package api_test

import (
	"context"
	"strings"
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/conv"
	"jighub/internal/store"
	"jighub/internal/wiki"
)

// La wiki de otra instalación la trae quien mantiene el destino, con sus versiones a nombre de texto y sin menciones; una
// página que ya está no se toca.
func TestAPITraerPaginaDeWiki(t *testing.T) {
	f := setup(t)
	cs := conv.New(f.pool, f.q)
	svc := wiki.New(f.q, cs, authz.New(f.q), community.New(f.pool, f.q))
	f.a.SetTools(api.Tools{Conv: cs})
	f.a.SetWiki(api.WikiTools{Wiki: svc})
	ctx := context.Background()
	if err := f.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: f.org.ID, ProjectID: f.pub.ID, UserID: &f.ana.ID, Role: "maintainer"}); err != nil {
		t.Fatal(err)
	}
	const url = "/api/v1/projects/acme/abierto/wiki/import-page"
	in := `{"title":"Guia","body":"final","author":"beto","older":[{"body":"@beto ve #1","note":"2025-01-02","author":"beto"}]}`
	for name, tok := range map[string]string{
		"sin mantener":          f.token(t, f.beto, f.beto, authz.ProjectRead, authz.ProjectLand),
		"token sin administrar": f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectLand),
		"token sin escribir":    f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectSettings),
	} {
		if code, o, _ := f.send("POST", url, tok, in); code != 403 {
			t.Errorf("%s: %d %v", name, code, o)
		}
	}
	maint := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectSettings, authz.ProjectLand)
	if code, o, _ := f.send("POST", url, maint, in); code != 200 || o["created"] != true {
		t.Fatalf("traer: %d %v", code, o)
	}
	if code, o, _ := f.send("POST", url, maint, strings.Replace(in, "final", "otra cosa", 1)); code != 200 || o["existing"] != true {
		t.Errorf("repetir: %d %v", code, o)
	}
	var revs, mine int
	if err := f.pool.QueryRow(ctx, `SELECT count(*), count(author_id) FROM wiki_revisions WHERE project_id = $1 AND author_name = 'zip:beto'`, f.pub.ID).Scan(&revs, &mine); err != nil {
		t.Fatal(err)
	}
	var now, old string
	if err := f.pool.QueryRow(ctx, `SELECT c.body, v.body FROM wiki_pages p JOIN conv_comments c ON c.id = p.comment_id JOIN conv_revisions v ON v.comment_id = c.id WHERE p.project_id = $1`,
		f.pub.ID).Scan(&now, &old); err != nil {
		t.Fatal(err)
	}
	if revs != 2 || mine != 0 || now != "final" || strings.HasPrefix(old, "@beto") || strings.Contains(old, " #1") {
		t.Errorf("guardado: %d versiones, %d con cuenta, %q, %q", revs, mine, now, old)
	}
}
