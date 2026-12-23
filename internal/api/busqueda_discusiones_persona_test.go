package api_test

import (
	"context"
	"net/http"
	"net/url"
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
)

// users.kind es person|agent y los filtros hablan de user|agent: cada uno tiene que encontrar lo suyo.
func TestAPIBuscarDiscusionesPersonaOAgente(t *testing.T) {
	f := setup(t)
	f.withIssues()
	f.withCommunity()
	f.a.SetTools(api.Tools{SearchDB: f.pool})
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := f.pool.Exec(context.Background(), sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`UPDATE projects SET discussions_on = true`)
	ana := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectComment)
	base := "/api/v1/projects/acme/abierto/discussions"
	for _, body := range []string{
		`{"category":"preguntas","title":"De una persona","body":"Pregunto."}`,
		`{"category":"preguntas","title":"De un agente","body":"Pregunto."}`,
	} {
		if code, obj, _ := f.send("POST", base, ana, body); code != http.StatusCreated {
			t.Fatalf("abrir: %d %v", code, obj)
		}
	}
	exec(`UPDATE discussions SET author_id = $1, author_name = $2 WHERE title = 'De un agente'`, f.bot.ID, f.bot.Handle)
	code, obj, _ := f.send("POST", base+"/1/comments", ana, `{"body":"Así."}`)
	if code != http.StatusCreated {
		t.Fatalf("responder: %d %v", code, obj)
	}
	root, _ := obj["id"].(string)
	if code, obj, _ = f.send("PATCH", base+"/1", ana, `{"answer_comment_id":"`+root+`"}`); code != http.StatusOK {
		t.Fatalf("marcar: %d %v", code, obj)
	}
	check := func(want map[string]int) {
		t.Helper()
		for query, n := range want {
			code, obj, rows := f.send("GET", "/api/v1/search/discussions?q="+url.QueryEscape(query), ana, "")
			if code != http.StatusOK || len(rows) != n {
				t.Errorf("%q: %d %d %v, quería %d", query, code, len(rows), obj, n)
			}
		}
	}
	check(map[string]int{"is:persona": 1, "is:humano": 1, "is:agente": 1, "respuesta:persona": 1, "respuesta:agente": 0})
	exec(`UPDATE conv_comments SET author_kind = 'agent' WHERE id = $1`, root)
	check(map[string]int{"respuesta:persona": 0, "respuesta:agente": 1})
}
