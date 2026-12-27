package migrate_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/conv"
	_ "jighub/internal/escritura"
	"jighub/internal/jigd"
	"jighub/internal/migrate"
	"jighub/internal/proposals"
	"jighub/internal/rls"
	"jighub/internal/store"
	"jighub/internal/trunks"
)

// stubJig es lo que pide abrir una propuesta con archivos: la punta y el contenido de antes.
type stubJig struct{ proposals.Jig }

func (stubJig) Log(context.Context, string, uint64, uint64, int) (jigd.LogResult, error) {
	return jigd.LogResult{Tip: 6}, nil
}

func (stubJig) Tree(context.Context, string, uint64, string) (jigd.Tree, error) {
	return jigd.Tree{}, nil
}

func (stubJig) ReadFile(_ context.Context, _ string, _ uint64, path string, _ int64) ([]byte, jigd.CatInfo, error) {
	if path != "README.md" {
		return nil, jigd.CatInfo{}, &jigd.Error{Code: "NotFound"}
	}
	return []byte("# app\n"), jigd.CatInfo{}, nil
}

// Un pull request abierto entra como propuesta de quien lo escribió fuera, sin cuenta: quien migra no la aprueba como otra
// persona si es su autor en el origen o no se puede saber, y una cuenta que se llame igual no gana nada.
func TestElPullAbiertoNoDaPermisosANadie(t *testing.T) {
	headSHA, baseSHA, blobSHA := strings.Repeat("a", 40), strings.Repeat("b", 40), strings.Repeat("c", 40)
	for _, c := range []struct {
		name, token, viewer string
		counts              bool
	}{
		{"con token y es quien lo escribió", "tk", "Ana", false},
		{"con token y es otra persona", "tk", "otra", true},
		{"sin token", "", "ana", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := newEnv(t)
			homonym, err := e.q.CreateUser(e.ctx, store.CreateUserParams{Handle: "ana", DisplayName: "Ana de aquí"})
			if err != nil {
				t.Fatal(err)
			}
			cs := conv.New(e.pool, e.q)
			svc := proposals.New(e.pool, e.q, stubJig{}, cs, trunks.New(e.q, &fakeMarks{}))
			svc.SetAccess(e.svc.Authz)
			cs.Register(svc.Kind())
			e.svc.Proposals = svc
			e.gh.open = []map[string]any{{"number": 7, "title": "Saluda", "body": "Cambia el README.", "state": "open", "user": map[string]any{"login": "ana"},
				"html_url": "https://github.com/acme/app/pull/7", "created_at": "2025-01-02T03:04:05Z", "updated_at": "2025-01-02T03:04:05Z",
				"head": map[string]any{"ref": "saluda", "sha": headSHA}, "base": map[string]any{"ref": "main", "sha": baseSHA}}}
			e.gh.api = map[string]any{
				"/compare/" + baseSHA + "..." + headSHA: map[string]any{"merge_base_commit": map[string]any{"sha": shaPull1},
					"files": []any{map[string]any{"filename": "README.md", "status": "modified", "sha": blobSHA}}},
				"/git/trees/" + headSHA: map[string]any{"tree": []any{map[string]any{"path": "README.md", "mode": "100644"}}},
				"/git/blobs/" + blobSHA: map[string]any{"encoding": "base64", "size": 12, "content": base64.StdEncoding.EncodeToString([]byte("# app\nhola\n"))},
			}
			e.gh.graphql = func(w http.ResponseWriter, _ *http.Request) {
				_, _ = w.Write([]byte(`{"data":{"viewer":{"login":"` + c.viewer + `"}}}`))
			}
			req := e.existing(migrate.PiecePulls)
			req.Token = c.token
			for range 2 { // repetir la migración no abre otra
				m := e.start(req)
				e.run(m.ID)
			}
			ctx := rls.WithOrg(e.ctx, e.org.ID)
			imported, err := e.q.GetPullImport(e.ctx, store.GetPullImportParams{ProjectID: e.proj.ID, Source: "github.com/acme/app", SourceNumber: 7})
			if err != nil || imported.Proposal == nil {
				t.Fatalf("no entró como propuesta: %+v %v", imported, err)
			}
			var total int
			if err := e.pool.QueryRow(e.ctx, "SELECT count(*) FROM proposals WHERE project_id = $1", e.proj.ID).Scan(&total); err != nil || total != 1 {
				t.Fatalf("propuestas = %d (%v)", total, err)
			}
			pr, err := svc.Get(ctx, e.proj, int(*imported.Proposal))
			if err != nil || pr.Author.ID != uuid.Nil || pr.Author.Handle != "github:ana" || pr.State != proposals.StateOpen {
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

type scanJig struct{ stubJig }

// ProjectInfo dice que el proyecto tiene escrito que las claves no entran.
func (scanJig) ProjectInfo(context.Context, string) (jigd.Info, error) {
	return jigd.Info{Scan: json.RawMessage(`{"source":"jig.toml","keys_content":"block"}`)}, nil
}

// Una solicitud abierta que trae una clave, en un proyecto que las frena, no entra como propuesta: queda como issue, sin ella.
func TestViaClaveSolicitudAbierta(t *testing.T) {
	headSHA, baseSHA, blobSHA := strings.Repeat("a", 40), strings.Repeat("b", 40), strings.Repeat("c", 40)
	key := "AKIA" + "Q7RXM2PL9KD4WZTN" // de mentira, armada aquí
	content := "# app\nk = " + key + "\n"
	e := newEnv(t)
	cs := conv.New(e.pool, e.q)
	svc := proposals.New(e.pool, e.q, scanJig{}, cs, trunks.New(e.q, &fakeMarks{}))
	svc.SetAccess(e.svc.Authz)
	cs.Register(svc.Kind())
	e.svc.Proposals = svc
	e.gh.open = []map[string]any{{"number": 7, "title": "Saluda", "body": "Cambia el README.", "state": "open", "user": map[string]any{"login": "ana"},
		"html_url": "https://github.com/acme/app/pull/7", "created_at": "2025-01-02T03:04:05Z", "updated_at": "2025-01-02T03:04:05Z",
		"head": map[string]any{"ref": "saluda", "sha": headSHA}, "base": map[string]any{"ref": "main", "sha": baseSHA}}}
	e.gh.api = map[string]any{
		"/compare/" + baseSHA + "..." + headSHA: map[string]any{"merge_base_commit": map[string]any{"sha": shaPull1},
			"files": []any{map[string]any{"filename": "README.md", "status": "modified", "sha": blobSHA}}},
		"/git/trees/" + headSHA: map[string]any{"tree": []any{map[string]any{"path": "README.md", "mode": "100644"}}},
		"/git/blobs/" + blobSHA: map[string]any{"encoding": "base64", "size": len(content), "content": base64.StdEncoding.EncodeToString([]byte(content))},
	}
	e.mirror.scan = `{"source":"jig.toml","keys_content":"block"}`
	e.gh.lineComments[7] = []map[string]any{{"id": 701, "body": "¿Esto va aquí?", "path": "README.md", "side": "RIGHT", "original_line": 2,
		"diff_hunk": "@@ -1 +1,2 @@\n # app\n+k = " + key, "user": ghUserObj("revisora"), "created_at": "2025-01-02T03:04:06Z"}}
	m := e.start(e.existing(migrate.PiecePulls))
	e.run(m.ID)
	if n := e.count("SELECT count(*) FROM conv_comments WHERE project_id = $1 AND body LIKE '%¿Esto va aquí?%'", e.proj.ID); n != 1 {
		t.Errorf("el comentario de línea no llegó: %d", n)
	}
	if n := e.count("SELECT count(*) FROM conv_comments WHERE project_id = $1 AND strpos(body, $2) > 0", e.proj.ID, key); n != 0 {
		t.Errorf("la clave quedó citada en %d comentarios", n)
	}
	var proposed, asIssue int
	if err := e.pool.QueryRow(e.ctx, "SELECT (SELECT count(*) FROM proposals WHERE project_id = $1), (SELECT count(*) FROM issues WHERE project_id = $1 AND title = 'Saluda')", e.proj.ID).Scan(&proposed, &asIssue); err != nil {
		t.Fatal(err)
	}
	notes := fmt.Sprint(e.notes(m.ID))
	if proposed != 0 || asIssue != 1 || !strings.Contains(notes, "freno de claves") || strings.Contains(notes, key) {
		t.Errorf("propuestas %d, issues %d: %s", proposed, asIssue, notes)
	}
}

// El trozo citado de un comentario de línea es código: con las reglas escritas, el que tiene una clave o es de un archivo que
// no entra no se cita, ni en el cambio unido ni en el issue del cerrado. El comentario entra igual. Sin reglas no cambia nada.
func TestViaClaveTrozoCitado(t *testing.T) {
	key := "AKIA" + "Q7RXM2PL9KD4WZTN"         // de mentira, armada aquí
	entorno := "solo-en-el-archivo-de-entorno" // no parece nada: lo frena el nombre del archivo
	line := func(id int, body, path, added string) map[string]any {
		return map[string]any{"id": id, "body": body, "path": path, "side": "RIGHT", "original_line": 1,
			"diff_hunk": "@@ -0,0 +1 @@\n+" + added, "user": ghUserObj("revisora"), "created_at": "2025-01-02T03:04:05Z"}
	}
	for _, c := range []struct {
		name, scan string
		quoted     bool
	}{
		{"con reglas", `{"source":"jig.toml","keys_content":"block","env":"block"}`, false},
		{"sin reglas", "", true},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := newEnv(t)
			e.mirror.scan = c.scan
			e.gh.lineComments[1] = []map[string]any{line(901, "en el unido", "auth/login.go", "k = "+key), line(902, "sin nada raro", "auth/otro.go", "func Hola() {}")}
			e.gh.lineComments[2] = []map[string]any{line(903, "en el cerrado", "config/app.go", "k = "+key), line(904, "en el de entorno", "deploy/.env", "MODO="+entorno)}
			m := e.start(e.existing(migrate.PiecePulls))
			e.run(m.ID)
			for _, body := range []string{"en el unido", "sin nada raro", "en el cerrado", "en el de entorno"} {
				if n := e.count("SELECT count(*) FROM conv_comments WHERE project_id = $1 AND strpos(body, $2) > 0", e.proj.ID, body); n != 1 {
					t.Errorf("comentario %q: %d", body, n)
				}
			}
			for _, secret := range []string{key, entorno} {
				if n := e.count("SELECT count(*) FROM conv_comments WHERE project_id = $1 AND strpos(body, $2) > 0", e.proj.ID, secret); (n > 0) != c.quoted {
					t.Errorf("citado en %d comentarios, se quería citar: %v", n, c.quoted)
				}
			}
			if n := e.count("SELECT count(*) FROM conv_comments WHERE project_id = $1 AND strpos(body, 'func Hola() {}') > 0", e.proj.ID); n != 1 {
				t.Errorf("el trozo sin claves no se citó: %d", n)
			}
		})
	}
}
