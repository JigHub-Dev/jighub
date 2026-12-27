package migrate_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"strings"
	"testing"

	"jighub/internal/jigd"
	"jighub/internal/store"
	"jighub/internal/trunks"
)

// La historia subida: @1 (shaBase) y @2, la fusión (shaMerge) que trajo la rama con shaSide.
const (
	shaBase  = "1000000000000000000000000000000000000001"
	shaMerge = "2000000000000000000000000000000000000002"
	shaSide  = "3000000000000000000000000000000000000003"
)

// diffMirror es el espejo falso que además da el diff de @2.
type diffMirror struct {
	*fakeMirror
	diff string
}

func (m diffMirror) Call(ctx context.Context, op string, args map[string]any, out any) error {
	if d, ok := out.(*jigd.Diff); ok && op == "diff" && args["tx"] == uint64(2) && args["path"] == "a.go" {
		d.Files = []jigd.FileDiff{{Path: "a.go", Diff: m.diff}}
		return nil
	}
	return m.fakeMirror.Call(ctx, op, args, out)
}

// Con la historia subida solo están los commits de la línea principal: lo de las ramas fusionadas se sitúa con la historia
// del origen, las etiquetas sin versión quedan como marcadores sin avisar y los comentarios de línea, en su línea del diff.
func TestLoDeLasRamasLasEtiquetasYLasLineasNoSePierden(t *testing.T) {
	e := newEnv(t)
	marks, told := &fakeMarks{}, 0
	tr := trunks.New(e.q, marks)
	tr.OnChange = func(context.Context, store.Project, string, trunks.Change) { told++ }
	e.svc.Releases = testReleases(t, e.q, tr, e.lab)
	e.mirror.tip, e.mirror.shas = 2, map[uint64]string{}
	// El pull request comentó la línea 1 de entonces; en @2 ese texto quedó en la línea 3.
	e.svc.Mirror = diffMirror{e.mirror, "@@ -1,0 +1,4 @@\n+package a\n+\n+func Hola() {}\n+// fin\n"}
	if err := e.q.AddSourceCommits(e.ctx, store.AddSourceCommitsParams{ProjectID: e.proj.ID, Shas: []string{shaBase, shaMerge}, Txs: []int64{1, 2}, Exacts: []bool{true, true}}); err != nil {
		t.Fatal(err)
	}
	parent := func(sha string, ps ...string) map[string]any {
		list := []any{}
		for _, p := range ps {
			list = append(list, map[string]any{"sha": p})
		}
		return map[string]any{"sha": sha, "parents": list}
	}
	e.gh.commits = []map[string]any{parent(shaMerge, shaBase, shaSide), parent(shaSide, shaBase), parent(shaBase)}
	e.gh.tags = []map[string]any{
		{"name": "v0.1", "commit": map[string]any{"sha": shaBase}}, // sin versión
		{"name": "v0.2", "commit": map[string]any{"sha": shaSide}}, // con versión, en la rama
		{"name": "v0.3", "commit": map[string]any{"sha": shaSide}}, // sin versión, en la rama
	}
	e.gh.releases = []map[string]any{{"tag_name": "v0.2", "name": "Desde la rama", "body": "Notas", "html_url": "https://github.com/acme/app/releases/tag/v0.2",
		"created_at": ts(2, 9), "published_at": ts(2, 10), "author": ghUserObj("maint")}}
	e.gh.pulls = []map[string]any{ghPullObj(1, "A la rama", "", shaSide, ts(5, 12), ts(6, 12))}
	e.gh.comments, e.gh.reviews = map[int][]map[string]any{}, map[int][]map[string]any{}
	e.gh.lineComments = map[int][]map[string]any{1: {
		{"id": 301, "body": "¿Y el saludo?", "path": "a.go", "side": "RIGHT", "original_line": 1, "diff_hunk": "@@ -0,0 +1 @@\n+func Hola() {}", "user": ghUserObj("revisora"), "created_at": ts(5, 13)},
		{"id": 302, "body": "Ya está", "path": "a.go", "side": "RIGHT", "original_line": 1, "diff_hunk": "@@ -0,0 +1 @@\n+func Hola() {}", "in_reply_to_id": 301, "user": ghUserObj("octo-cat"), "created_at": ts(5, 14)},
		{"id": 303, "body": "Esto sobra", "path": "a.go", "side": "RIGHT", "original_line": 7, "diff_hunk": "@@ -0,0 +7 @@\n+borrado después", "user": ghUserObj("revisora"), "created_at": ts(5, 15)},
	}}

	m := e.start(e.existing("releases", "pulls"))
	e.run(m.ID)

	// La versión de la rama queda como borrador en @2, sin marcador; la etiqueta sin versión de la línea principal, como marcador.
	rel, err := e.svc.Releases.Get(e.ctx, e.proj.ID, "v0.2")
	if err != nil || !rel.Draft || rel.Tx != 2 || !strings.Contains(rel.NotesMD, "como borrador") {
		t.Errorf("versión de la rama = %+v, %v", rel, err)
	}
	if len(marks.markers) != 1 || marks.markers[0].Name != "v0.1" || marks.markers[0].Tx != 1 || told != 0 {
		t.Errorf("marcadores = %+v, avisos %d", marks.markers, told)
	}
	wantStep(t, e.step(m.ID, "releases"), 1, 0, 0, 1, 0)
	if s := e.step(m.ID, "releases"); !strings.Contains(s.Detail, "1 etiqueta sin versión como marcador") {
		t.Errorf("detalle = %q", s.Detail)
	}
	if n := e.notes(m.ID); !strings.Contains(n["releases/etiqueta v0.3"].Message, "@2") {
		t.Errorf("notas = %+v", n)
	}
	// Lo leído de las ramas se guarda: la próxima vez no hace falta volver a leer la historia.
	if n := e.count("SELECT count(*) FROM source_commits WHERE sha = $1 AND tx = 2 AND NOT exact", shaSide); n != 1 {
		t.Errorf("commit de la rama sin guardar: %d", n)
	}
	// El pull request unido a la rama cuelga de @2.
	wantStep(t, e.step(m.ID, "pulls"), 1, 1, 0, 0, 0)
	if n := e.count("SELECT count(*) FROM conv_comments WHERE subject_kind='land' AND subject_key='2' AND anchor_path='a.go' AND anchor_side='new' AND anchor_line=3 AND anchor_tx=2"); n != 1 {
		t.Errorf("comentarios anclados = %d", n)
	}
	if n := e.count("SELECT count(*) FROM conv_comments r JOIN conv_comments c ON c.thread_id = r.id WHERE r.anchor_line=3 AND c.body LIKE '%Ya está%'"); n != 1 {
		t.Errorf("respuestas en su hilo = %d", n)
	}
	// Lo que ya no está en el diff se conserva con el trozo que comentaba.
	if n := e.count("SELECT count(*) FROM conv_comments WHERE anchor_path IS NULL AND body LIKE '%+borrado después%' AND body LIKE '%Esto sobra%'"); n != 1 {
		t.Errorf("comentario sin línea con su trozo = %d", n)
	}
}

// Con muchos pull requests, sus comentarios salen de las listas del repositorio y llega lo mismo.
func TestLosComentariosDeMuchosPullRequestsSalenDeLasListas(t *testing.T) {
	e := newEnv(t)
	e.gh.repoLists, e.gh.perPage = true, 100
	e.gh.pulls = nil
	e.gh.comments, e.gh.reviews, e.gh.lineComments = map[int][]map[string]any{}, map[int][]map[string]any{}, map[int][]map[string]any{}
	for n := 1; n <= 9; n++ {
		e.gh.pulls = append(e.gh.pulls, ghPullObj(n, "Cambio", "", shaPull2, "", ts(7, 12)))
		e.gh.comments[n] = []map[string]any{{"id": 100 + n, "body": "charla", "user": ghUserObj("a"), "created_at": ts(5, 13)}}
		e.gh.lineComments[n] = []map[string]any{{"id": 200 + n, "body": "en la línea", "path": "a.go", "original_line": 1, "user": ghUserObj("a"), "created_at": ts(5, 14)}}
	}
	m := e.start(e.existing("pulls"))
	e.run(m.ID)

	wantStep(t, e.step(m.ID, "pulls"), 9, 9, 0, 0, 0)
	for _, body := range []string{"%charla%", "%en la línea%"} {
		if n := e.count("SELECT count(*) FROM conv_comments WHERE body LIKE $1", body); n != 9 {
			t.Errorf("comentarios %s = %d, quería 9", body, n)
		}
	}
	perThread := 0
	for _, uri := range e.gh.requested() {
		p, _, _ := strings.Cut(uri, "?")
		if strings.HasSuffix(p, "/comments") && p != "/repos/acme/app/issues/comments" && p != "/repos/acme/app/pulls/comments" {
			perThread++
		}
	}
	if perThread != 10 { // los cinco primeros, con sus dos listas cada uno
		t.Errorf("peticiones de comentarios por pull request = %d: %v", perThread, e.gh.requested())
	}
}

// El «.sha256» que el origen publica junto a un archivo es el que jighub ya da: no cuenta como adjunto perdido. El de una
// suma que no es esa se sigue diciendo.
func TestLaSumaPublicadaNoCuentaComoAdjuntoPerdido(t *testing.T) {
	e := newEnv(t)
	e.mirror.shas[3] = shaRelOne
	sum := sha256.Sum256([]byte("hola"))
	line := hex.EncodeToString(sum[:]) + "  app.bin\n"
	of := sha256.Sum256([]byte(line))
	e.gh.releases[0]["assets"] = []any{
		map[string]any{"id": 2, "name": "app.bin.sha256", "size": len(line), "state": "uploaded", "digest": "sha256:" + hex.EncodeToString(of[:])},
		map[string]any{"id": 1, "name": "app.bin", "size": 4, "state": "uploaded"},
		map[string]any{"id": 3, "name": "otro.bin.sha256", "size": len(line), "state": "uploaded"},
	}
	inner := e.gh.srv.Config.Handler
	e.gh.srv.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/releases/assets/") {
			_, _ = io.WriteString(w, "hola")
			return
		}
		inner.ServeHTTP(w, r)
	})
	m := e.start(e.existing("releases"))
	e.run(m.ID)

	if s := e.step(m.ID, "releases"); !strings.Contains(s.Detail, "1 adjunto, 1 suma .sha256 que jighub ya calcula, 1 adjunto sin traer") {
		t.Errorf("detalle = %q", s.Detail)
	}
}
