package api_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/codesearch/fakejigd"
	"jighub/internal/deps"
	"jighub/internal/store"
	"jighub/internal/tokens"
)

// Un token limitado a unos proyectos solo saca de ellos: ni el nombre, ni una arista, ni un orden, ni una versión distinta de
// los demás. Y de una organización ajena, nada.
func TestAlcanceDelMapaDeDependencias(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	files := map[string]string{
		"go.mod":     "module example.com/lib\n\nrequire example.com/dep v1.0.0\n",
		"app/go.mod": "module example.com/app\n\nrequire (\n\texample.com/lib v1.2.0\n\texample.com/dep v1.1.0\n)\n",
	}
	fj := fakejigd.New(t, fakejigd.Repo{Project: "abierto", Versions: []fakejigd.Version{{Agent: "ana", Motive: "crea", Task: "t1", Files: files}}})
	f.a.SetTools(api.Tools{JD: fj.Client, Deps: &deps.Service{Q: f.q, Pool: f.pool, Authz: authz.New(f.q)}})
	for _, indexed := range []struct {
		p    store.Project
		path string
	}{{f.pub, "go.mod"}, {f.priv, "app/go.mod"}} {
		raw, _ := json.Marshal([]map[string]any{{"path": indexed.path, "op": "add", "size": len(files[indexed.path])}})
		if err := f.q.SetIndexState(ctx, store.SetIndexStateParams{ProjectID: indexed.p.ID, IndexedTip: 1}); err != nil {
			t.Fatal(err)
		}
		if err := f.q.InsertPathTouches(ctx, store.InsertPathTouchesParams{ProjectID: indexed.p.ID, Tx: 1, Touches: raw}); err != nil {
			t.Fatal(err)
		}
	}
	// Otra organización en la que ana está, y una en la que no.
	other := func(slug string, member bool) store.Project {
		t.Helper()
		org, err := f.q.CreateOrg(ctx, store.CreateOrgParams{Slug: slug, Name: slug})
		if err != nil {
			t.Fatal(err)
		}
		if member {
			if err := f.q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: org.ID, UserID: f.ana.ID, Role: "contributor"}); err != nil {
				t.Fatal(err)
			}
		}
		p, err := f.q.CreateProject(ctx, store.CreateProjectParams{OrgID: org.ID, Slug: "secreto-" + slug, Name: "S", JigdProject: "secreto-" + slug, Visibility: "private"})
		if err != nil {
			t.Fatal(err)
		}
		if member { // ser de la organización no basta para leer uno privado
			if err := f.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: org.ID, ProjectID: p.ID, UserID: &f.ana.ID, Role: "reader"}); err != nil {
				t.Fatal(err)
			}
		}
		return p
	}
	mine := other("propia", true)
	other("ajena", false)
	limited := func(projects ...uuid.UUID) string {
		t.Helper()
		raw, _, err := f.tok.Create(ctx, f.caller(f.ana), tokens.CreateInput{Owner: f.ana, Name: "solo",
			Permissions: []authz.Action{authz.ProjectRead}, ProjectIDs: projects})
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	onlyPublic, onlyPrivate, elsewhere := limited(f.pub.ID), limited(f.priv.ID), limited(mine.ID)
	whole := f.token(t, f.ana, f.ana, authz.ProjectRead)
	for _, c := range []struct {
		title, org, query, token string
		code                     int
		want, nots               []string
	}{
		{"entero", "acme", "", whole, 200, []string{"acme/abierto", "acme/cerrado", "v1.1.0"}, []string{"secreto"}},
		{"solo el público", "acme", "", onlyPublic, 200, []string{"acme/abierto", `"edges":[]`, `"order":[]`, `"versions":[]`},
			[]string{"cerrado", "example.com/app", "app/go.mod", "v1.1.0"}},
		{"solo el privado", "acme", "", onlyPrivate, 200, []string{"acme/cerrado", `"edges":[]`, `"versions":[]`},
			[]string{"abierto", "example.com/lib", "v1.0.0"}},
		{"from fuera del token", "acme", "?from=cerrado", onlyPublic, 400, nil, []string{"acme/cerrado"}},
		{"token de otra organización", "acme", "", elsewhere, 404, nil, []string{"abierto", "cerrado", "example.com"}},
		{"organización ajena", "ajena", "", whole, 404, nil, []string{"secreto"}},
		{"from de otra organización", "acme", "?from=propia/secreto-propia", whole, 400, nil, []string{`"projects"`}},
	} {
		code, obj, _ := f.send("GET", "/api/v1/orgs/"+c.org+"/dependency-map"+c.query, c.token, "")
		raw, _ := json.Marshal(obj)
		got := string(raw)
		if code != c.code {
			t.Errorf("%s: %d %s", c.title, code, got)
			continue
		}
		for _, w := range c.want {
			if !strings.Contains(got, w) {
				t.Errorf("%s: falta %s en %s", c.title, w, got)
			}
		}
		for _, n := range c.nots {
			if strings.Contains(got, n) {
				t.Errorf("%s: sobra %s en %s", c.title, n, got)
			}
		}
	}
}
