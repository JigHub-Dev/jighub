package migrate_test

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"jighub/internal/migrate"
	"jighub/internal/store"
)

const discToken = "ghp_token_de_prueba"

// fakeDiscussions imita lo que se pide por GraphQL: la lista (una por página), los comentarios y las respuestas.
type fakeDiscussions struct {
	disabled bool
	denied   bool
	limitAt  int // esta petición (desde 1) contesta con el límite agotado
	asked    int
	list     []map[string]any
	comments map[string][]map[string]any // por id de discusión
}

func ghNode(id, author, body string, extra map[string]any) map[string]any {
	n := map[string]any{"id": id, "body": body, "url": "https://github.com/acme/app/discussions/1#" + id, "createdAt": ts(3, 10),
		"isAnswer": false, "isMinimized": false, "deletedAt": nil, "author": ghUserObj(author),
		"replies": map[string]any{"pageInfo": map[string]any{"hasNextPage": false, "endCursor": ""}, "nodes": []any{}}}
	for k, v := range extra {
		n[k] = v
	}
	return n
}

func ghDisc(id string, number int, title, category, slug string, answerable bool, comments int) map[string]any {
	return map[string]any{"id": id, "number": number, "title": title, "body": "Hola @ana, mira #4", "url": "https://github.com/acme/app/discussions/" + strconv.Itoa(number),
		"closed": false, "locked": false, "createdAt": ts(2, 10), "author": ghUserObj("octo-cat"),
		"category": map[string]any{"id": "C_" + slug, "name": category, "slug": slug, "description": "", "isAnswerable": answerable},
		"labels":   map[string]any{"nodes": []any{map[string]any{"name": "duda"}}}, "poll": nil, "comments": map[string]any{"totalCount": comments}}
}

func newFakeDiscussions(f *fakeGitHub) *fakeDiscussions {
	q := ghDisc("D_1", 7, "¿Cómo se instala?", "Q&A", "q-a", true, 2)
	q["closed"] = true
	answer := ghNode("DC_2", "maint", "Con el instalador", map[string]any{"isAnswer": true})
	first := ghNode("DC_1", "luis", "A mí también me pasa", map[string]any{"replies": map[string]any{
		"pageInfo": map[string]any{"hasNextPage": false, "endCursor": ""}, "nodes": []any{ghNode("DC_1a", "octo-cat", "Gracias", nil)}}})
	hidden := ghNode("DC_3", "spam", "Compra aquí", map[string]any{"isMinimized": true})
	idea := ghDisc("D_2", 9, "Un tema nuevo", "Hoja de ruta", "hoja-de-ruta", false, 0)
	d := &fakeDiscussions{list: []map[string]any{q, idea}, comments: map[string][]map[string]any{"D_1": {first, answer, hidden}}}
	f.graphql = d.serve
	return d
}

func (d *fakeDiscussions) serve(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Query     string         `json:"query"`
		Variables map[string]any `json:"variables"`
	}
	_ = json.NewDecoder(r.Body).Decode(&in)
	d.asked++
	reply := func(v any) { _ = json.NewEncoder(w).Encode(v) }
	switch {
	case d.asked == d.limitAt:
		w.Header().Set("X-RateLimit-Remaining", "0")
		w.Header().Set("X-RateLimit-Resource", "graphql")
		reply(map[string]any{"errors": []any{map[string]any{"message": "API rate limit exceeded"}}})
	case d.denied:
		reply(map[string]any{"errors": []any{map[string]any{"type": "FORBIDDEN", "message": "Resource not accessible by personal access token"}}})
	case strings.Contains(in.Query, "hasDiscussionsEnabled"):
		at, _ := strconv.Atoi(strOf(in.Variables["after"]))
		nodes := []any{}
		if !d.disabled && at < len(d.list) {
			nodes = append(nodes, d.list[at])
		}
		reply(map[string]any{"data": map[string]any{"repository": map[string]any{"hasDiscussionsEnabled": !d.disabled, "discussions": map[string]any{
			"totalCount": len(d.list), "pageInfo": map[string]any{"hasNextPage": at+1 < len(d.list), "endCursor": strconv.Itoa(at + 1)}, "nodes": nodes}}}})
	default:
		reply(map[string]any{"data": map[string]any{"node": map[string]any{"comments": map[string]any{
			"pageInfo": map[string]any{"hasNextPage": false, "endCursor": ""}, "nodes": d.comments[strOf(in.Variables["id"])]}}}})
	}
}

func strOf(v any) string {
	s, _ := v.(string)
	return s
}

func (e *env) bringDiscussions(token string) store.Migration {
	e.t.Helper()
	req := e.existing(migrate.PieceDiscussions)
	req.Token = token
	m := e.start(req)
	e.run(m.ID)
	return e.get(m.ID)
}

func (e *env) discussionCount() int {
	return e.count("SELECT count(*) FROM discussions WHERE project_id = $1", e.proj.ID)
}

func (e *env) commentCount() int {
	return e.count("SELECT count(*) FROM conv_comments WHERE project_id = $1 AND subject_kind = 'discussion' AND role = 'comment'", e.proj.ID)
}

func TestDiscussionsComeWithThreadsAnswerAndState(t *testing.T) {
	e := newEnv(t)
	newFakeDiscussions(e.gh)
	m := e.bringDiscussions(discToken)
	if m.State != migrate.StDone {
		t.Fatalf("estado %s: %s", m.State, m.Error)
	}
	d, err := e.q.GetDiscussion(e.ctx, store.GetDiscussionParams{ProjectID: e.proj.ID, Number: 1})
	if err != nil {
		t.Fatal(err)
	}
	if d.State != "cerrada" || d.AuthorID != nil || d.AuthorName != "github:octo-cat" || d.AnswerCommentID == nil {
		t.Errorf("discusión: %+v", d)
	}
	cat, err := e.q.GetDiscussionCategoryByID(e.ctx, d.CategoryID)
	if err != nil || cat.Slug != "preguntas" || cat.Kind != "pregunta" {
		t.Errorf("la de preguntas de GitHub entra en la de jighub: %+v, %v", cat, err)
	}
	if n := e.count("SELECT count(*) FROM discussion_categories WHERE project_id = $1 AND slug = 'hoja-de-ruta'", e.proj.ID); n != 1 {
		t.Errorf("la categoría que faltaba no se creó: %d", n)
	}
	if n := e.commentCount(); n != 3 {
		t.Errorf("comentarios = %d, quería 3 (el oculto no entra)", n)
	}
	if n := e.count("SELECT count(*) FROM conv_comments WHERE project_id = $1 AND thread_id IS NOT NULL", e.proj.ID); n != 1 {
		t.Errorf("respuestas en hilo = %d", n)
	}
	if n := e.count("SELECT count(*) FROM conv_comments WHERE id = $1 AND body LIKE '%Con el instalador%'", *d.AnswerCommentID); n != 1 {
		t.Error("la respuesta marcada no es la del origen")
	}
	// Ni avisos ni referencias, y lo oculto no está en ninguna parte.
	if n := e.count("SELECT count(*) FROM notifications"); n != 0 {
		t.Errorf("se avisó a alguien: %d", n)
	}
	if n := e.count("SELECT count(*) FROM conv_comments WHERE body LIKE '%Compra aquí%'"); n != 0 {
		t.Error("entró un comentario oculto")
	}
	detail := e.step(m.ID, migrate.PieceDiscussions).Detail
	for _, want := range []string{"3 comentarios y respuestas", "quedó fuera 1 oculto o borrado", "votos", "2 nuevos"} {
		if !strings.Contains(detail, want) {
			t.Errorf("el resumen no dice %q: %s", want, detail)
		}
	}
	for _, a := range e.gh.authHeaders() {
		if a != "Bearer "+discToken {
			t.Errorf("cabecera de autorización inesperada: %q", a)
		}
	}
	for _, p := range e.gh.requested() {
		if strings.Contains(p, discToken) {
			t.Errorf("el token fue en la dirección: %s", p)
		}
	}

	// Repetir no duplica; lo nuevo del origen sí entra.
	again := e.bringDiscussions(discToken)
	if again.State != migrate.StDone || e.discussionCount() != 2 || e.commentCount() != 3 {
		t.Errorf("repetir duplicó: %s, %d discusiones, %d comentarios", again.State, e.discussionCount(), e.commentCount())
	}
}

func TestDiscussionsWithoutTokenAreSkippedAndSaid(t *testing.T) {
	e := newEnv(t)
	f := newFakeDiscussions(e.gh)
	m := e.bringDiscussions("")
	s := e.step(m.ID, migrate.PieceDiscussions)
	if m.State != migrate.StDone || s.State != migrate.StepSkipped || !strings.Contains(s.Detail, "token") {
		t.Errorf("estado %s, pieza %s: %s", m.State, s.State, s.Detail)
	}
	if f.asked != 0 || e.discussionCount() != 0 {
		t.Errorf("sin token no se pide nada por GraphQL: %d peticiones", f.asked)
	}
}

func TestDiscussionsStayOutAndSayWhy(t *testing.T) {
	for name, c := range map[string]struct {
		prepare func(e *env, f *fakeDiscussions)
		want    string
	}{
		"apagadas en jighub": {func(e *env, _ *fakeDiscussions) {
			if _, err := e.pool.Exec(e.ctx, "UPDATE projects SET discussions_on = false WHERE id = $1", e.proj.ID); err != nil {
				e.t.Fatal(err)
			}
		}, "apagadas"},
		"más visible que el origen": {func(e *env, _ *fakeDiscussions) {
			if _, err := e.pool.Exec(e.ctx, "UPDATE projects SET visibility = 'internal' WHERE id = $1", e.proj.ID); err != nil {
				e.t.Fatal(err)
			}
		}, "más reservado"},
		"sin discusiones en el origen": {func(_ *env, f *fakeDiscussions) { f.disabled = true }, "no tiene las discusiones"},
		"el token no las puede leer":   {func(_ *env, f *fakeDiscussions) { f.denied = true }, "no dejó leerlas"},
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			f := newFakeDiscussions(e.gh)
			c.prepare(e, f)
			m := e.bringDiscussions(discToken)
			detail := e.step(m.ID, migrate.PieceDiscussions).Detail
			if m.State != migrate.StDone || !strings.Contains(detail, c.want) || e.discussionCount() != 0 {
				t.Errorf("estado %s, %d discusiones, resumen: %s", m.State, e.discussionCount(), detail)
			}
		})
	}
}

func TestDiscussionsWaitForTheLimitAndGoOn(t *testing.T) {
	e := newEnv(t)
	f := newFakeDiscussions(e.gh)
	f.limitAt = 3 // tras la primera página y su conversación
	m := e.bringDiscussions(discToken)
	if m.State != migrate.StWaiting || e.discussionCount() != 1 {
		t.Fatalf("estado %s con %d discusiones", m.State, e.discussionCount())
	}
	e.run(m.ID)
	s := e.step(m.ID, migrate.PieceDiscussions)
	if e.get(m.ID).State != migrate.StDone || e.discussionCount() != 2 || e.commentCount() != 3 || s.Created != 2 || !strings.Contains(s.Detail, "quedó fuera 1") {
		t.Errorf("tras esperar: %d discusiones, %d comentarios, %d nuevas: %s", e.discussionCount(), e.commentCount(), s.Created, s.Detail)
	}
}

// Los `#N` de una discusión que apuntan a un issue también traído vuelven a enlazar.
func TestDiscussionRefsToImportedIssuesLinkAgain(t *testing.T) {
	e := newEnv(t)
	newFakeDiscussions(e.gh)
	req := e.existing(migrate.PieceIssues, migrate.PieceDiscussions)
	req.Token = discToken
	m := e.start(req)
	e.run(m.ID)
	if m = e.get(m.ID); m.State != migrate.StDone {
		t.Fatalf("estado %s: %s", m.State, m.Error)
	}
	n := e.count("SELECT count(*) FROM conv_comments WHERE project_id = $1 AND subject_kind = 'discussion' AND role = 'description' AND body LIKE '%mira #%'", e.proj.ID)
	if n != 2 {
		t.Errorf("descripciones con el enlace = %d, quería 2", n)
	}
}
