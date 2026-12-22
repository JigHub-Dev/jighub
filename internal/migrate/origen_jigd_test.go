package migrate_test

import (
	"bytes"
	"context"
	"net/http/cgi"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/authz"
	"jighub/internal/jigd"
	"jighub/internal/jigdtest"
	"jighub/internal/migrate"
	"jighub/internal/onboarding"
	"jighub/internal/releases"
	"jighub/internal/store"
	"jighub/internal/trunks"
)

// mergedRepo arma un repositorio con dos fusiones y lo sirve por HTTP. Devuelve la dirección y el SHA de cada confirmación por nombre.
//
//	@1 uno ─ @2 dos ─ @3 fusion (trae «rama») ─ @4 tres ─ @5 vacia ─ @6 fusionaldia (trae «aldia»)
//
// «rama» sale de uno, así que su árbol no es el de la fusión; «aldia» sale de la punta, así que el suyo sí.
func mergedRepo(t *testing.T) (url string, shas map[string]string) {
	t.Helper()
	root := t.TempDir()
	src := filepath.Join(root, "src")
	if err := os.MkdirAll(src, 0o755); err != nil {
		t.Fatal(err)
	}
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = src
		cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + root, "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null",
			"GIT_AUTHOR_NAME=Ana", "GIT_AUTHOR_EMAIL=ana@example.com", "GIT_COMMITTER_NAME=Ana", "GIT_COMMITTER_EMAIL=ana@example.com"}
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	shas = map[string]string{}
	keep := func(name string) { shas[name] = git("rev-parse", "HEAD") }
	commit := func(name string) {
		if err := os.WriteFile(filepath.Join(src, name+".txt"), []byte(name+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		git("add", "-A")
		git("commit", "-q", "-m", name)
		keep(name)
	}
	git("init", "-q", "-b", "main")
	commit("uno")
	git("switch", "-q", "-c", "rama")
	commit("rama")
	git("switch", "-q", "main")
	commit("dos")
	git("merge", "-q", "--no-ff", "rama", "-m", "fusion")
	keep("fusion")
	commit("tres")
	git("commit", "-q", "--allow-empty", "-m", "vacia")
	keep("vacia")
	git("switch", "-q", "-c", "aldia")
	commit("aldia")
	git("switch", "-q", "main")
	git("merge", "-q", "--no-ff", "aldia", "-m", "fusionaldia")
	keep("fusionaldia")
	git("clone", "-q", "--bare", src, filepath.Join(root, "srv", "app.git"))
	h := &cgi.Handler{Path: filepath.Join(git("--exec-path"), "git-http-backend"), Env: []string{"GIT_PROJECT_ROOT=" + filepath.Join(root, "srv"), "GIT_HTTP_EXPORT_ALL=1"}}
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return srv.URL + "/app.git", shas
}

// Con fusiones, el espejo de jig cambia los SHA: la importación guarda qué @N es cada confirmación del origen y una migración posterior,
// ya sin clon, enlaza con eso las versiones y los pull requests.
func TestMigraUnRepositorioConFusiones(t *testing.T) {
	jd := jigdtest.Start(t)
	url, sha := mergedRepo(t)
	e := newEnv(t)
	jc := jigd.New(jd.Socket)

	var queue []uuid.UUID
	code := &onboarding.Service{Pool: e.pool, Q: e.q, Authz: authz.New(e.q), JD: jc, Policy: onboarding.Policy{AllowHTTP: true, AllowPrivate: true},
		WorkDir: t.TempDir(), MasterKey: bytes.Repeat([]byte{7}, 32),
		Enqueue: func(_ context.Context, _ pgx.Tx, id uuid.UUID) error { queue = append(queue, id); return nil }}
	imp, err := code.StartImport(e.ctx, e.caller(e.admin), onboarding.ImportRequest{Org: e.org, URL: url, Name: "fusiones", Visibility: authz.VisPrivate, History: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := code.Run(e.ctx, imp.ID, true); err != nil {
		t.Fatal(err)
	}
	imp, err = e.q.GetImport(e.ctx, imp.ID)
	if err != nil || imp.State != onboarding.StDone || imp.ProjectID == nil {
		t.Fatalf("importación: %s %q %v", imp.State, imp.Error, err)
	}
	proj, err := e.q.GetProjectByID(e.ctx, *imp.ProjectID)
	if err != nil {
		t.Fatal(err)
	}

	rows, err := e.q.ListSourceCommits(e.ctx, proj.ID)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]migrate.Place{}
	for _, c := range rows {
		got[c.Sha] = migrate.Place{Tx: uint64(c.Tx), Exact: c.Exact}
	}
	want := map[string]migrate.Place{"uno": {1, true}, "dos": {2, true}, "fusion": {3, true}, "rama": {3, false}, "tres": {4, true}, "vacia": {5, true},
		"fusionaldia": {6, true}, "aldia": {6, true}}
	for name, at := range want {
		if got[sha[name]] != at {
			t.Errorf("%s = %+v, quería %+v", name, got[sha[name]], at)
		}
	}
	if len(got) != len(want) {
		t.Errorf("confirmaciones guardadas = %d, quería %d", len(got), len(want))
	}
	// El caso que fallaba: el espejo de jig no tiene el SHA de la fusión ni el de lo posterior.
	ix, err := migrate.BuildIndex(e.ctx, jc, proj.JigdProject)
	if err != nil {
		t.Fatal(err)
	}
	if ix.Find(sha["dos"]).Tx != 2 || ix.Find(sha["fusion"]).Tx != 0 || ix.Find(sha["tres"]).Tx != 0 {
		t.Errorf("espejo: dos=%+v fusion=%+v tres=%+v", ix.Find(sha["dos"]), ix.Find(sha["fusion"]), ix.Find(sha["tres"]))
	}

	// Repetir sobre el proyecto ya importado, con las versiones y un pull request que apuntan a esos SHA.
	e.gh.tags, e.gh.releases = nil, nil
	for i, tag := range []string{"tres", "fusion", "rama", "aldia"} {
		e.gh.tags = append(e.gh.tags, map[string]any{"name": "v-" + tag, "commit": map[string]any{"sha": sha[tag]}})
		e.gh.releases = append(e.gh.releases, map[string]any{"tag_name": "v-" + tag, "name": tag, "body": "", "html_url": "", "draft": false, "prerelease": false,
			"created_at": ts(i+1, 9), "published_at": ts(i+1, 10), "author": nil})
	}
	e.gh.pulls = []map[string]any{
		ghPullObj(1, "Fusionado", "", sha["fusion"], ts(5, 12), ts(6, 12)),
		ghPullObj(2, "Fusionado en una rama", "", sha["rama"], ts(7, 12), ts(8, 12)),
	}
	e.gh.comments, e.gh.reviews, e.gh.lineComments = nil, nil, nil
	e.svc.Mirror = jc
	e.svc.Releases = releases.New(e.q, jc, trunks.New(e.q, jc), e.lab, t.TempDir())
	req := e.existing(migrate.PieceReleases, migrate.PiecePulls)
	req.Project = &proj
	m, err := e.svc.Start(e.ctx, e.caller(e.admin), req)
	if err != nil {
		t.Fatal(err)
	}
	e.run(m.ID)
	if done := e.get(m.ID); done.State != migrate.StDone {
		t.Fatalf("migración: %s %q", done.State, done.Error)
	}
	for tag, tx := range map[string]int64{"v-tres": 4, "v-fusion": 3, "v-aldia": 6} {
		rel, err := e.svc.Releases.Get(e.ctx, proj.ID, tag)
		if err != nil || int64(rel.Tx) != tx {
			t.Errorf("%s = @%d (%v), quería @%d", tag, rel.Tx, err, tx)
		}
	}
	wantStep(t, e.step(m.ID, "releases"), 4, 3, 0, 1, 0)
	if n := e.notes(m.ID)["releases/v-rama"]; !strings.Contains(n.Message, "llegó al tronco de jig en @3") {
		t.Errorf("nota de la etiqueta en la rama = %q", n.Message)
	}
	wantStep(t, e.step(m.ID, "pulls"), 2, 2, 0, 0, 0)
	for n, through := range map[int32]bool{1: false, 2: true} {
		pi, err := e.q.GetPullImport(e.ctx, store.GetPullImportParams{ProjectID: proj.ID, Source: source, SourceNumber: n})
		if err != nil || pi.Tx != 3 {
			t.Errorf("pull request #%d = @%d (%v), quería @3", n, pi.Tx, err)
		}
		said := e.count("SELECT count(*) FROM conv_comments WHERE project_id = $1 AND subject_key = '3' AND body LIKE $2 AND body LIKE '%llegó al tronco en @3%'",
			proj.ID, "%pull/"+string(rune('0'+n))+")%")
		if (said == 1) != through {
			t.Errorf("pull request #%d: dice que llegó por otra rama = %v, quería %v", n, said == 1, through)
		}
	}
}
