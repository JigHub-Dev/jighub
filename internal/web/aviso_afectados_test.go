package web_test

import (
	"context"
	"maps"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"jighub/internal/codesearch/fakejigd"
	"jighub/internal/jobs"
	"jighub/internal/store"
	"jighub/internal/symbols"
)

// Al proponer quitar lo que otro proyecto usa, quien lo mantiene recibe un aviso; quien lo apagó, no; repetir no repite.
func TestAvisoALosAfectados(t *testing.T) {
	files := map[string]string{
		"lib/go.mod":    "module example.com/lib\n",
		"lib/util/u.go": "package util\n\nfunc Agujero() {}\n",
		"app/go.mod":    "module example.com/app\n\nrequire example.com/lib v1.0.0\n",
		"app/main.go":   "package main\n\nimport \"example.com/lib/util\"\n\nfunc main() { util.Agujero() }\n",
	}
	e := newBusqEnv(t, fakejigd.Repo{Project: "jig", Versions: []fakejigd.Version{{Agent: "ana", Motive: "crea", Task: "t1", Files: maps.Clone(files)}}})
	ctx := context.Background()
	equipo, err := e.q.GetOrgBySlug(ctx, "equipo")
	if err != nil {
		t.Fatal(err)
	}
	crea := func(slug string, paths ...string) store.Project {
		t.Helper()
		p, err := e.q.CreateProject(ctx, store.CreateProjectParams{OrgID: equipo.ID, Slug: slug, Name: slug, JigdProject: slug, Visibility: "private"})
		if err != nil {
			t.Fatal(err)
		}
		var touches []string
		for _, path := range paths {
			touches = append(touches, `{"path":"`+path+`","op":"add","size":1}`)
		}
		if err := e.q.SetIndexState(ctx, store.SetIndexStateParams{ProjectID: p.ID, IndexedTip: 1}); err != nil {
			t.Fatal(err)
		}
		if err := e.q.InsertPathTouches(ctx, store.InsertPathTouchesParams{ProjectID: p.ID, Tx: 1, Touches: []byte("[" + strings.Join(touches, ",") + "]")}); err != nil {
			t.Fatal(err)
		}
		if err := e.q.SetTouchTip(ctx, store.SetTouchTipParams{ProjectID: p.ID, TouchTip: 1}); err != nil {
			t.Fatal(err)
		}
		for _, path := range paths {
			if symbols.LangOf(path) != "" {
				if err := (&symbols.Service{Q: e.q}).IndexContent(ctx, p, path, 1, []byte(files[path])); err != nil {
					t.Fatal(err)
				}
			}
		}
		return p
	}
	lib := crea("lib", "lib/go.mod", "lib/util/u.go")
	crea("app", "app/go.mod", "app/main.go")
	member := func(handle string) store.User {
		t.Helper()
		u, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: handle, DisplayName: handle})
		if err != nil {
			t.Fatal(err)
		}
		if err := e.q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: equipo.ID, UserID: u.ID, Role: "owner"}); err != nil {
			t.Fatal(err)
		}
		return u
	}
	beto, caro := member("beto"), member("caro")
	if err := e.q.SetAffectedNotice(ctx, store.SetAffectedNoticeParams{UserID: caro.ID, Enabled: false}); err != nil {
		t.Fatal(err)
	}

	e.srv.Proposals().SetTrunkSyncInline(true)
	w := e.postForm(t, "/equipo/lib/propuestas", url.Values{"titulo": {"Quita"}, "modo": {"archivo"}, "base": {"1"},
		"ruta": {"lib/util/u.go"}, "contenido": {"package util\n"}})
	if w.Code != http.StatusSeeOther {
		t.Fatalf("proponer: %d %s", w.Code, w.Body.String())
	}
	for range 2 {
		if err := e.srv.RunAffectedNotice(ctx, jobs.AffectedNoticeArgs{ProjectID: lib.ID, Number: 1}); err != nil {
			t.Fatal(err)
		}
	}
	count := func(u store.User) (n int) {
		t.Helper()
		if err := e.pl.QueryRow(ctx, `SELECT count(*) FROM notifications WHERE user_id = $1 AND kind = 'afecta-fuera' AND body LIKE '%Agujero (quitada)%'`,
			u.ID).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if got := count(beto); got != 1 {
		t.Errorf("a quien mantiene: %d avisos, se esperaba 1", got)
	}
	if got := count(caro); got != 0 {
		t.Errorf("a quien lo apagó: %d avisos", got)
	}
}
