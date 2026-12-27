package migrate_test

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/conv"
	"jighub/internal/migrate"
	"jighub/internal/proposals"
	"jighub/internal/rls"
	"jighub/internal/store"
	"jighub/internal/trunks"
)

// openOrigin es un GitLab, un Gitea o un Bitbucket de prueba con peticiones abiertas: routes da el JSON de cada ruta, y lo que no está es un 404.
type openOrigin struct {
	srv    *httptest.Server
	routes map[string]any
}

func newOpenOrigin(t *testing.T) *openOrigin {
	o := &openOrigin{}
	o.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		path := r.URL.Path
		if r.URL.Query().Get("format") == "meta" {
			path += "?meta"
		}
		v, ok := o.routes[path]
		if byState, is := v.(map[string]any); is && byState["_state"] != nil {
			v, ok = byState["_other"], true
			if r.URL.Query().Get("state") == byState["_state"] {
				v = byState["_list"]
			}
		}
		if raw, is := v.([]byte); is {
			w.Header().Set("Content-Type", "text/plain")
			_, _ = w.Write(raw)
			return
		}
		if to, is := v.(string); is {
			http.Redirect(w, r, to, http.StatusFound)
			return
		}
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"message":"404"}`))
			return
		}
		_ = json.NewEncoder(w).Encode(v)
	}))
	t.Cleanup(o.srv.Close)
	return o
}

var (
	otherHead, otherBase, otherBlob = strings.Repeat("a", 40), strings.Repeat("b", 40), strings.Repeat("c", 40)
	otherContent                    = map[string]any{"encoding": "base64", "size": 12, "content": base64.StdEncoding.EncodeToString([]byte("# app\nhola\n"))}
)

func openGitLab(o *openOrigin, viewer string, bot bool) {
	const root = "/projects/acme/app"
	mr := map[string]any{"iid": 7, "title": "Saluda", "description": "Cambia el README.", "state": "opened", "author": map[string]any{"username": "ana"},
		"web_url": o.srv.URL + "/acme/app/-/merge_requests/7", "created_at": "2025-01-02T03:04:05Z", "updated_at": "2025-01-02T03:04:05Z",
		"sha": otherHead, "source_branch": "saluda", "target_branch": "main"}
	// El segundo apunta a otra rama: no se pierde, queda como issue que dice por qué.
	aside := map[string]any{"iid": 8, "title": "Aparte", "description": "", "state": "opened", "author": map[string]any{"username": "beto"},
		"web_url": o.srv.URL + "/acme/app/-/merge_requests/8", "created_at": "2025-01-03T03:04:05Z", "updated_at": "2025-01-03T03:04:05Z",
		"sha": otherHead, "source_branch": "otra", "target_branch": "version-1"}
	o.routes = map[string]any{
		root:                                   map[string]any{"path_with_namespace": "acme/app", "web_url": o.srv.URL + "/acme/app", "visibility": "public", "default_branch": "main", "merge_requests_enabled": true},
		"/user":                                map[string]any{"username": viewer, "bot": bot},
		root + "/merge_requests":               map[string]any{"_state": "opened", "_list": []any{mr, aside}, "_other": []any{}},
		root + "/merge_requests/7":             map[string]any{"changes_count": "1", "diff_refs": map[string]any{"base_sha": shaPull1, "head_sha": otherHead}},
		root + "/merge_requests/7/diffs":       []any{map[string]any{"new_path": "README.md", "old_path": "README.md", "b_mode": "100644"}},
		root + "/repository/files/README.md":   otherContent,
		root + "/merge_requests/7/notes":       []any{},
		root + "/merge_requests/8/notes":       []any{},
		root + "/merge_requests/7/discussions": []any{},
		root + "/merge_requests/8/discussions": []any{},
	}
}

func openGitea(o *openOrigin, viewer string, _ bool) {
	const root = "/repos/acme/app"
	pull := func(n int, login, title, base string) map[string]any {
		return map[string]any{"number": n, "title": title, "body": "Cambia el README.", "state": "open", "user": map[string]any{"login": login},
			"merge_base": shaPull1, "created_at": "2025-01-02T03:04:05Z", "updated_at": "2025-01-02T03:04:05Z",
			"head": map[string]any{"ref": "saluda", "sha": otherHead}, "base": map[string]any{"ref": base, "sha": otherBase}}
	}
	o.routes = map[string]any{
		root:                             map[string]any{"full_name": "acme/app", "default_branch": "main", "has_pull_requests": true},
		"/user":                          map[string]any{"login": viewer},
		root + "/pulls":                  map[string]any{"_state": "open", "_list": []any{pull(7, "ana", "Saluda", "main"), pull(8, "beto", "Aparte", "version-1")}, "_other": []any{}},
		root + "/pulls/7/files":          []any{map[string]any{"filename": "README.md", "status": "changed"}},
		root + "/git/trees/" + otherHead: map[string]any{"tree": []any{map[string]any{"path": "README.md", "mode": "100644", "sha": otherBlob}}},
		root + "/git/blobs/" + otherBlob: otherContent,
		root + "/issues/7/comments":      []any{},
		root + "/issues/8/comments":      []any{},
		root + "/pulls/7/reviews":        []any{},
		root + "/pulls/8/reviews":        []any{},
	}
}

// openBitbucket: el merge request y el diffstat van como los da Bitbucket, con commits abreviados y una redirección.
func openBitbucket(o *openOrigin, viewer string, app bool) {
	const root = "/repositories/acme/app"
	head, base := otherHead[:12], otherBase[:12]
	pull := func(n int, login, title, branch string) map[string]any {
		return map[string]any{"id": n, "title": title, "summary": map[string]any{"raw": "Cambia el README."}, "state": "OPEN",
			"author": map[string]any{"nickname": login, "uuid": "{" + login + "}"}, "created_on": "2025-01-02T03:04:05Z", "updated_on": "2025-01-02T03:04:05Z",
			"source":      map[string]any{"branch": map[string]any{"name": "saluda"}, "commit": map[string]any{"hash": head}},
			"destination": map[string]any{"branch": map[string]any{"name": branch}, "commit": map[string]any{"hash": base}}}
	}
	kind := "user"
	if app {
		kind = "app_user"
	}
	side := map[string]any{"path": "README.md"}
	empty := map[string]any{"values": []any{}}
	o.routes = map[string]any{
		root:    map[string]any{"full_name": "acme/app", "is_private": false, "mainbranch": map[string]any{"name": "main"}},
		"/user": map[string]any{"uuid": "{" + strings.ToLower(viewer) + "}", "type": kind},
		root + "/pullrequests": map[string]any{"_state": "OPEN", "_other": empty,
			"_list": map[string]any{"values": []any{pull(7, "ana", "Saluda", "main"), pull(8, "beto", "Aparte", "version-1")}}},
		root + "/merge-base/" + head + ".." + base: map[string]any{"hash": shaPull1},
		root + "/pullrequests/7/diffstat":          o.srv.URL + root + "/diffstat/acme",
		root + "/diffstat/acme":                    map[string]any{"values": []any{map[string]any{"status": "modified", "old": side, "new": side}}},
		root + "/src/" + head + "/README.md?meta":  map[string]any{"type": "commit_file", "attributes": []any{}, "size": 11},
		root + "/src/" + head + "/README.md":       []byte("# app\nhola\n"),
		root + "/pullrequests/7/comments":          empty,
		root + "/pullrequests/8/comments":          empty,
	}
}

func TestLaPeticionAbiertaDeFueraNoDaPermisosANadie(t *testing.T) {
	for _, origin := range []struct {
		provider, repo, source string
		serve                  func(*openOrigin, string, bool)
	}{
		{"gitlab", gtServer + "/acme/app", "git.ejemplo.test/acme/app", openGitLab},
		{"gitea", gtServer + "/acme/app", "git.ejemplo.test/acme/app", openGitea},
		{"bitbucket", "acme/app", "bitbucket.org/acme/app", openBitbucket},
	} {
		for _, c := range []struct {
			name, token, viewer string
			bot, counts         bool
		}{
			{name: "con token y es quien la escribió", token: "tk", viewer: "Ana"},
			{name: "con token y es otra persona", token: "tk", viewer: "otra", counts: true},
			{name: "sin token", viewer: "ana"},
			{name: "con un token que no es de una persona", token: "tk", viewer: "project_5_bot_abc", bot: true},
		} {
			if c.bot && origin.provider == "gitea" {
				continue
			}
			t.Run(origin.provider+"/"+c.name, func(t *testing.T) {
				e := newEnv(t)
				o := newOpenOrigin(t)
				origin.serve(o, c.viewer, c.bot)
				e.svc.Bases[origin.provider] = o.srv.URL
				e.svc.Policy = publicDNS("203.0.113.7")
				homonym, err := e.q.CreateUser(e.ctx, store.CreateUserParams{Handle: "ana", DisplayName: "Ana de aquí"})
				if err != nil {
					t.Fatal(err)
				}
				cs := conv.New(e.pool, e.q)
				svc := proposals.New(e.pool, e.q, stubJig{}, cs, trunks.New(e.q, &fakeMarks{}))
				svc.SetAccess(e.svc.Authz)
				cs.Register(svc.Kind())
				e.svc.Proposals = svc
				req := e.existing(migrate.PiecePulls)
				req.Provider, req.Repo, req.Token = origin.provider, origin.repo, c.token
				m := e.start(req)
				e.run(m.ID)
				notes := fmt.Sprint(e.notes(m.ID))
				again := e.start(req) // repetir la migración no abre otra
				e.run(again.ID)
				ctx := rls.WithOrg(e.ctx, e.org.ID)
				imported, err := e.q.GetPullImport(e.ctx, store.GetPullImportParams{ProjectID: e.proj.ID, Source: origin.source, SourceNumber: 7})
				if err != nil || imported.Proposal == nil {
					t.Fatalf("no entró como propuesta: %+v %v %s %v", imported, err, e.get(m.ID).Error, e.notes(m.ID))
				}
				var total int
				if err := e.pool.QueryRow(e.ctx, "SELECT count(*) FROM proposals WHERE project_id = $1", e.proj.ID).Scan(&total); err != nil || total != 1 {
					t.Fatalf("propuestas = %d (%v)", total, err)
				}
				var asIssue int
				if err := e.pool.QueryRow(e.ctx, "SELECT count(*) FROM issues WHERE project_id = $1 AND title = 'Aparte'", e.proj.ID).Scan(&asIssue); err != nil || asIssue != 1 || !strings.Contains(notes, "no es la principal") {
					t.Errorf("la que apunta a otra rama: %d issues (%v) %s", asIssue, err, notes)
				}
				pr, err := svc.Get(ctx, e.proj, int(*imported.Proposal))
				if err != nil || pr.Author.ID != uuid.Nil || pr.Author.Handle != origin.provider+":ana" || pr.State != proposals.StateOpen {
					t.Fatalf("propuesta = %+v (%v)", pr.Author, err)
				}
				if own, related, err := svc.ReviewRelation(ctx, e.proj, homonym, pr); err != nil || own || related {
					t.Errorf("la cuenta que se llama igual cuenta como autora: %v %v %v", own, related, err)
				}
				if !svc.NeedsRunApproval(ctx, e.proj, pr) {
					t.Error("sus pruebas correrían sin que nadie lo apruebe")
				}
				// Quien migra da su visto bueno: solo cuenta si consta que no la escribió.
				_, verr := svc.SubmitVerdict(ctx, e.proj, e.admin, pr.Number, proposals.VerdictInput{Version: pr.Rev, Verdict: proposals.VerdictApprove})
				st, err := svc.ReviewState(ctx, e.proj, pr)
				if err != nil {
					t.Fatal(err)
				}
				if got := st.Approvals == 1; got != c.counts {
					t.Errorf("visto bueno de quien migra: cuenta=%v, se esperaba %v (%v)", got, c.counts, verr)
				}
				var told int
				if err := e.pool.QueryRow(e.ctx, "SELECT count(*) FROM notifications").Scan(&told); err != nil || told != 0 {
					t.Errorf("se avisó a alguien: %d (%v)", told, err)
				}
			})
		}
	}
}
