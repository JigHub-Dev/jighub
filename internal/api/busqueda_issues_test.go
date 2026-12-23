package api_test

import (
	"context"
	"encoding/json"
	"net/url"
	"strings"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/proposals"
	"jighub/internal/tokens"
)

// GET /api/v1/search/issues solo encuentra y solo cuenta lo que el token puede leer, y nunca borradores de revisión ni
// comentarios ocultos.
func TestBusquedaDeIssuesYPropuestasAPI(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	f.withIssues()
	cs := conv.New(f.pool, f.q)
	svc := proposals.New(f.pool, f.q, &apiJig{}, cs, nil)
	cs.Register(svc.Kind())
	svc.SetAccess(authz.New(f.q))
	f.a.SetTools(api.Tools{Conv: cs, SearchDB: f.pool})
	f.a.SetProposals(api.ProposalTools{Props: svc})

	ana := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectComment, authz.ProjectLand, authz.ProjectPropose)
	beto := f.token(t, f.beto, f.beto, authz.ProjectRead)
	create := func(path, body string) {
		t.Helper()
		if code, obj, _ := f.send("POST", "/api/v1/projects/acme/"+path, ana, body); code != 201 {
			t.Fatalf("crear en %s: %d %v", path, code, obj)
		}
	}
	create("abierto/issues", `{"title":"El login falla","assignees":["ana"]}`)
	create("cerrado/issues", `{"title":"Login zzoculta"}`)
	create("abierto/proposals", `{"title":"Arregla el login","files":[{"path":"docs/a.md","content":"x\n"}]}`)
	create("cerrado/proposals", `{"title":"Login zzoculta dos","files":[{"path":"docs/b.md","content":"x\n"}]}`)

	search := func(token, query, extra string) (items []any, total, raw, next string) {
		t.Helper()
		code, obj, _, h := f.get("/api/v1/search/issues?q="+url.QueryEscape(query)+extra, token)
		if code != 200 {
			t.Fatalf("%q: %d %v", query, code, obj)
		}
		b, _ := json.Marshal(obj)
		next, _ = obj["next_cursor"].(string)
		items, _ = obj["data"].([]any)
		return items, h.Get("X-Total-Count"), string(b), next
	}

	if code, _, _, _ := f.get("/api/v1/search/issues?q=login", ""); code != 401 {
		t.Fatalf("sin token: %d", code)
	}
	items, total, raw, _ := search(ana, "login", "")
	if len(items) != 4 || total != "4" || !strings.Contains(raw, "zzoculta") {
		t.Fatalf("con acceso a los dos: %d %s %s", len(items), total, raw)
	}
	items, total, raw, next := search(beto, "login", "")
	if len(items) != 2 || total != "2" || next != "" || strings.Contains(raw, "cerrado") || strings.Contains(raw, "zzoculta") {
		t.Fatalf("sin acceso al privado: %d %s %s", len(items), total, raw)
	}
	// Por su nombre, como si no existiera.
	for _, query := range []string{"login proyecto:acme/cerrado", "zzoculta", "proyecto:cerrado"} {
		if items, total, raw, _ = search(beto, query, ""); len(items) != 0 || total != "0" || strings.Contains(raw, "zzoculta") {
			t.Fatalf("%q ajeno: %d %s %s", query, len(items), total, raw)
		}
	}
	only, _, err := f.tok.Create(ctx, f.caller(f.ana), tokens.CreateInput{Owner: f.ana, Name: "solo", Permissions: []authz.Action{authz.ProjectRead}, ProjectIDs: []uuid.UUID{f.pub.ID}})
	if err != nil {
		t.Fatal(err)
	}
	if items, total, raw, _ = search(only, "login", ""); len(items) != 2 || total != "2" || strings.Contains(raw, "zzoculta") {
		t.Fatalf("token de un proyecto: %d %s %s", len(items), total, raw)
	}

	for query, want := range map[string]int{
		"login is:issue":                  2,
		"login is:propuesta":              2,
		"login is:open":                   4,
		"login is:closed":                 0,
		"login is:unida":                  0,
		"login asignado:yo":               1,
		"login autor:ana is:persona":      4,
		"login is:agente":                 0,
		"login desde:2999-01-01":          0,
		"login org:acme proyecto:abierto": 2,
		"etiqueta:no-existe":              0,
		"100%":                            0,
	} {
		if items, _, raw, _ = search(ana, query, ""); len(items) != want {
			t.Errorf("%q: %d, se esperaban %d: %s", query, len(items), want, raw)
		}
	}

	// De a uno: los cuatro, sin repetir ni saltar.
	seen := map[string]bool{}
	cursor := ""
	for range 4 {
		extra := "&limit=1"
		if cursor != "" {
			extra += "&cursor=" + url.QueryEscape(cursor)
		}
		items, _, _, cursor = search(ana, "login", extra)
		if len(items) != 1 {
			t.Fatalf("página: %v", items)
		}
		b, _ := json.Marshal(items[0])
		seen[string(b)] = true
	}
	if len(seen) != 4 || cursor != "" {
		t.Fatalf("paginación: %d distintos, cursor %q", len(seen), cursor)
	}

	// Un comentario oculto por moderación o todavía sin enviar no se encuentra.
	for _, body := range []string{"zzoculto en el hilo", "zzborrador sin enviar"} {
		if code, obj, _ := f.send("POST", "/api/v1/projects/acme/abierto/issues/1/comments", ana, `{"body":"`+body+`"}`); code != 201 {
			t.Fatalf("comentar: %d %v", code, obj)
		}
	}
	for _, word := range []string{"zzoculto", "zzborrador"} {
		if items, _, raw, _ = search(ana, word, ""); len(items) != 1 {
			t.Fatalf("antes de esconder %q: %s", word, raw)
		}
	}
	if _, err := f.pool.Exec(ctx, `INSERT INTO conv_moderation (project_id, subject_kind, subject_key, kind, comment_id, by_name)
		SELECT project_id, subject_kind, subject_key, 'hidden', id, 'ana' FROM conv_comments WHERE body = 'zzoculto en el hilo'`); err != nil {
		t.Fatal(err)
	}
	if _, err := f.pool.Exec(ctx, `UPDATE conv_comments SET pending_by = $1, anchor_path = 'a.go', anchor_line = 1, anchor_side = 'new' WHERE body = 'zzborrador sin enviar'`, f.ana.ID); err != nil {
		t.Fatal(err)
	}
	for _, word := range []string{"zzoculto", "zzborrador"} {
		if items, total, raw, _ = search(ana, word, ""); len(items) != 0 || total != "0" {
			t.Fatalf("%q no se debe encontrar: %s %s", word, total, raw)
		}
	}

	// De una propuesta también cuenta la conversación, no solo la descripción.
	f.exec(t, `INSERT INTO conv_comments (project_id, subject_kind, subject_key, author_kind, author_name, body)
		SELECT project_id, 'proposal', number::text, 'user', 'ana', 'zzhablado en la revisión' FROM proposals ORDER BY created_at, id LIMIT 1`)
	if items, _, raw, _ = search(ana, "zzhablado", ""); len(items) != 1 {
		t.Fatalf("el comentario de una propuesta: %s", raw)
	}
	// Y en la lista de propuestas del proyecto, con las mismas reservas.
	f.exec(t, `INSERT INTO conv_comments (project_id, subject_kind, subject_key, author_kind, author_name, body)
		SELECT project_id, 'proposal', number::text, 'user', 'ana', 'zzcallado en la revisión' FROM proposals ORDER BY created_at, id LIMIT 1`)
	f.exec(t, `INSERT INTO conv_moderation (project_id, subject_kind, subject_key, kind, comment_id, by_name)
		SELECT project_id, subject_kind, subject_key, 'hidden', id, 'ana' FROM conv_comments WHERE body = 'zzcallado en la revisión'`)
	for word, want := range map[string]int{"zzhablado": 1, "zzcallado": 0} {
		code, obj, _, _ := f.get("/api/v1/projects/acme/abierto/proposals?q="+word, ana)
		if items, _ := obj["data"].([]any); code != 200 || len(items) != want {
			t.Fatalf("lista de propuestas con %q: %d %v", word, code, obj)
		}
	}

	for _, bad := range []string{"", "hito:v1", "is:issue is:propuesta", "desde:ayer", strings.Repeat("a", 400)} {
		if code, obj, _, _ := f.get("/api/v1/search/issues?q="+url.QueryEscape(bad), ana); code != 422 || errCode(obj) != "invalid_query" {
			t.Errorf("%q: %d %v", bad, code, obj)
		}
	}
}
