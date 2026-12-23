package mcpsrv

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"jighub/internal/tokens"
)

const convComment = "00000000-0000-0000-0000-000000000001"

// Las herramientas de conversacion_mcp.go en la tabla de permisos_test.go: qué escribe cada una.
func init() {
	herramientas["edit_comment"] = herramientas["delete_comment"]
	h := herramientas["edit_comment"]
	h.args, h.escribe = nil, nil
	for _, c := range []struct{ kind, path string }{{"issue", "issues"}, {"proposal", "proposals"}, {"change", "changes"}, {"discussion", "discussions"}} {
		h.args = append(h.args, map[string]any{"project": "a/b", "comment_id": convComment, "body": "x", c.kind: 1})
		h.escribe = append(h.escribe, "PATCH /api/v1/projects/a/b/"+c.path+"/1/comments/"+convComment)
	}
	herramientas["edit_comment"] = h

	h.args = []map[string]any{{"project": "a/b", "issue": 1, "state": "subscribed"}, {"project": "a/b", "proposal": 2, "state": "muted_all"},
		{"project": "a/b", "discussion": 3, "state": "none"}}
	h.escribe = []string{"PUT /api/v1/projects/a/b/issues/1/subscription", "PUT /api/v1/projects/a/b/proposals/2/subscription",
		"DELETE /api/v1/projects/a/b/discussions/3/subscription"}
	herramientas["set_subscription"] = h

	h.args = []map[string]any{{"project": "a/b"}, {"project": "a/b", "add": []string{"cmd/"}}}
	h.escribe = []string{"PUT /api/v1/projects/a/b/path-watch"}
	herramientas["watch_paths"] = h

	h.args = []map[string]any{{"project": "a/b", "number": 1, "add": []string{"bug"}, "remove": []string{"idea"}}}
	h.escribe = []string{"DELETE /api/v1/projects/a/b/discussions/1/labels/idea", "PUT /api/v1/projects/a/b/discussions/1/labels/bug"}
	herramientas["label_discussion"] = h

	h.args, h.escribe = []map[string]any{{}, {"done": true, "snoozed": true}}, nil
	herramientas["list_notifications"] = h
	h.args = []map[string]any{{"project": "a/b"}, {"query": "base", "state": "answered"}}
	herramientas["list_questions"] = h
	h.args = []map[string]any{{}}
	herramientas["today_summary"] = h
}

// conversationAPI apunta lo que se le pide (método, ruta y consulta, y el cuerpo) y contesta lo que haya para esa ruta.
func conversationAPI(answers map[string]string, seen *[]string) (*session, context.Context) {
	api := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		line := r.Method + " " + r.URL.RequestURI()
		if s := strings.TrimSpace(string(body)); s != "" && s != "null" {
			line += " " + s
		}
		*seen = append(*seen, line)
		w.Header().Set("Content-Type", "application/json")
		out := answers[r.Method+" "+r.URL.Path]
		if out == "" {
			out = `{}`
		}
		_, _ = io.WriteString(w, out)
	})
	ctx := context.Background()
	return &session{d: Deps{API: api, Internal: func(ctx context.Context, _ tokens.Principal, _ string) context.Context { return ctx }}, req: ctx}, ctx
}

func TestCorregirComentarioYSeguirPorMCP(t *testing.T) {
	var seen []string
	s, ctx := conversationAPI(nil, &seen)
	if _, err := s.editComment(ctx, editCommentInput{Project: "a/b", CommentID: convComment, Body: "nuevo", Discussion: 4}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.setSubscription(ctx, subscriptionSetInput{Project: "a/b", Issue: 2, State: "muted"}); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"PATCH /api/v1/projects/a/b/discussions/4/comments/" + convComment + ` {"body":"nuevo"}`,
		`PUT /api/v1/projects/a/b/issues/2/subscription {"state":"muted"}`,
	}
	if strings.Join(seen, "\n") != strings.Join(want, "\n") {
		t.Errorf("pidió:\n%s", strings.Join(seen, "\n"))
	}
	seen = nil
	if _, err := s.editComment(ctx, editCommentInput{Project: "a/b", CommentID: convComment, Body: "x", Issue: 1, Proposal: 2}); err == nil {
		t.Error("dos hilos a la vez no valen")
	}
	if _, err := s.setSubscription(ctx, subscriptionSetInput{Project: "a/b", Issue: 1, State: "muted_all"}); err == nil {
		t.Error("muted_all es solo de propuestas")
	}
	if len(seen) != 0 {
		t.Errorf("no tenía que pedir nada: %v", seen)
	}
}

func TestAvisosPreguntasYHoyPorMCP(t *testing.T) {
	var seen []string
	s, ctx := conversationAPI(map[string]string{
		"GET /api/v1/user/notifications": `{"data":[{"id":"7","urgency":"normal","state":"nueva","title":"zzaviso","count":2}],"next_cursor":"7"}`,
		"GET /api/v1/projects/a/b/questions": `{"data":[{"id":"q1","agent":"zzagente","question":"zzpregunta","options":["zzsi","zzno"],
			"state":"answered","answer":"zzrespuesta","answered_by":"ana"}]}`,
		"GET /api/v1/user/today": `{"changes":3,"agents":[{"agent":"zzagente","changes":3,"projects":["a/b"]}],
			"questions":[{"project":"a/b","agent":"zzagente","question":"zzpregunta","asked_at":"2026-12-22T10:00:00Z"}],"pending":[{"count":2}]}`,
	}, &seen)
	check := func(out string, err error, wants ...string) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		for _, w := range wants {
			if !strings.Contains(out, w) {
				t.Errorf("falta %q en:\n%s", w, out)
			}
		}
		if fuera := sellado.ReplaceAllString(out, ""); strings.Contains(fuera, "zz") {
			t.Errorf("texto ajeno fuera de las marcas:\n%s", fuera)
		}
	}
	out, err := s.listNotifications(ctx, notificationListInput{Done: true})
	check(out, err, "[7]", "zzaviso", "x2", "cursor=7")
	out, err = s.listQuestions(ctx, questionListInput{Project: "a/b", Agent: "uno"})
	check(out, err, "zzpregunta", "zzsi | zzno", "zzrespuesta")
	out, err = s.todaySummary(ctx, todayInput{})
	check(out, err, "en 24 horas: 3", "Avisos sin ver: 2", "zzpregunta", "2026-12-22 10:00")
	want := []string{
		"GET /api/v1/user/notifications?done=true&limit=30",
		"GET /api/v1/projects/a/b/questions?agent=uno&limit=30",
		"GET /api/v1/user/today",
	}
	if strings.Join(seen, "\n") != strings.Join(want, "\n") {
		t.Errorf("pidió:\n%s", strings.Join(seen, "\n"))
	}
}

func TestRutasVigiladasYEtiquetasDeDiscusionPorMCP(t *testing.T) {
	var seen []string
	s, ctx := conversationAPI(map[string]string{
		"GET /api/v1/projects/a/b/path-watch":    `{"paths":["cmd/","docs/"]}`,
		"PUT /api/v1/projects/a/b/path-watch":    `{"paths":["cmd/","internal/"]}`,
		"GET /api/v1/projects/a/b/discussions/1": `{"labels":[{"name":"bug"}]}`,
	}, &seen)
	out, err := s.watchPaths(ctx, pathWatchInput{Project: "a/b", Add: []string{"internal/", "cmd/"}, Remove: []string{"docs/"}})
	if err != nil || !strings.Contains(out, "internal/") {
		t.Fatalf("%v: %s", err, out)
	}
	out, err = s.labelDiscussion(ctx, discussionLabelInput{Project: "a/b", Number: 1, Add: []string{"bug"}})
	if err != nil || !strings.Contains(out, "Etiquetas: bug") {
		t.Fatalf("%v: %s", err, out)
	}
	want := []string{
		"GET /api/v1/projects/a/b/path-watch",
		`PUT /api/v1/projects/a/b/path-watch {"paths":["cmd/","internal/"]}`,
		"PUT /api/v1/projects/a/b/discussions/1/labels/bug",
		"GET /api/v1/projects/a/b/discussions/1",
	}
	if strings.Join(seen, "\n") != strings.Join(want, "\n") {
		t.Errorf("pidió:\n%s", strings.Join(seen, "\n"))
	}
	seen = nil
	if _, err := s.labelDiscussion(ctx, discussionLabelInput{Project: "a/b", Number: 1, Add: []string{".."}}); err == nil || len(seen) != 0 {
		t.Errorf("etiqueta rara: %v %v", err, seen)
	}
}

// Sin body, edit_comment solo lee y da el etag; con ese etag, la escritura va con If-Match.
func TestCorregirComentarioSinPisarPorMCP(t *testing.T) {
	var pedido []string
	api := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		pedido = append(pedido, r.Method+" "+r.URL.Path+" "+r.Header.Get("If-Match"))
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet:
			w.Header().Set("ETag", `"abc"`)
			_, _ = io.WriteString(w, `{"id":"`+convComment+`","author":{"handle":"ana","kind":"person"},"body":"zztexto"}`)
		case r.Header.Get("If-Match") == `"viejo"`:
			w.WriteHeader(http.StatusPreconditionFailed)
			_, _ = io.WriteString(w, `{"error":{"code":"precondition_failed","message":"Cambió."}}`)
		default:
			_, _ = io.WriteString(w, `{}`)
		}
	})
	ctx := context.Background()
	s := &session{d: Deps{API: api, Internal: func(ctx context.Context, _ tokens.Principal, _ string) context.Context { return ctx }}, req: ctx}
	in := editCommentInput{Project: "a/b", CommentID: convComment, Issue: 1}
	out, err := s.editComment(ctx, in)
	if err != nil || !strings.Contains(out, "etag: abc") || !strings.Contains(out, "zztexto") {
		t.Fatalf("leer: %v\n%s", err, out)
	}
	in.Body, in.ETag = "nuevo", "abc"
	if _, err := s.editComment(ctx, in); err != nil {
		t.Fatal(err)
	}
	in.ETag = "viejo"
	if _, err := s.editComment(ctx, in); err == nil || !strings.Contains(err.Error(), "edit_comment sin body") {
		t.Errorf("con el viejo: %v", err)
	}
	ruta := "/api/v1/projects/a/b/issues/1/comments/" + convComment
	want := []string{"GET " + ruta + " ", "PATCH " + ruta + ` "abc"`, "PATCH " + ruta + ` "viejo"`}
	if strings.Join(pedido, "\n") != strings.Join(want, "\n") {
		t.Errorf("pidió:\n%s", strings.Join(pedido, "\n"))
	}
}
