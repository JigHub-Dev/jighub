package api_test

import (
	"context"
	"net/http"
	"testing"

	"jighub/internal/authz"
)

// Solo un comentario directo y a la vista es la respuesta aceptada; answered filtra las preguntas; borrada, deja de contar.
func TestAPIRespuestaAceptadaYPreguntasSinResponder(t *testing.T) {
	f := setup(t)
	f.withIssues()
	f.withCommunity()
	const base = "/api/v1/projects/acme/abierto/discussions"
	agent := f.token(t, f.bot, f.ana, authz.ProjectRead, authz.ProjectComment)
	other := f.token(t, f.beto, f.beto, authz.ProjectRead, authz.ProjectComment)

	for _, in := range []string{
		`{"category":"preguntas","title":"¿Cómo se instala?","body":"Pregunto."}`,
		`{"category":"general","title":"Saludos","body":"Hola."}`,
	} {
		if code, obj, _ := f.send("POST", base, agent, in); code != http.StatusCreated {
			t.Fatalf("abrir: %d %v", code, obj)
		}
	}
	code, obj, _ := f.send("POST", base+"/1/comments", other, `{"body":"Con el instalador."}`)
	if code != http.StatusCreated {
		t.Fatalf("responder: %d %v", code, obj)
	}
	root, _ := obj["id"].(string)
	code, obj, _ = f.send("POST", base+"/1/comments", other, `{"body":"Y reinicia.","thread_id":"`+root+`"}`)
	if code != http.StatusCreated {
		t.Fatalf("responder en el hilo: %d %v", code, obj)
	}
	nested, _ := obj["id"].(string)

	// Se busca en el título y en las respuestas, con el trozo que coincide; lo borrado no se encuentra (más abajo).
	code, obj, rows := f.send("GET", base+"?q=instalador", other, "")
	if code != http.StatusOK || len(rows) != 1 {
		t.Fatalf("se busca también en las respuestas: %d %v %v", code, obj, rows)
	}
	if first, _ := rows[0].(map[string]any); first["snippet"] != "Con el instalador." {
		t.Fatalf("con el trozo que coincide: %v", rows[0])
	}
	if _, _, rows = f.send("GET", base+"?q=%25", other, ""); len(rows) != 0 {
		t.Fatalf("un %% es un texto, no un comodín: %v", rows)
	}

	count := func(query string) int {
		t.Helper()
		code, obj, rows := f.send("GET", base+query, other, "")
		if code != http.StatusOK {
			t.Fatalf("%s: %d %v", query, code, obj)
		}
		return len(rows)
	}
	if n := count("?answered=false"); n != 1 {
		t.Fatalf("sin responder solo cuenta preguntas: %d", n)
	}
	if code, obj, _ = f.send("GET", base+"?answered=quizas", other, ""); code != http.StatusBadRequest {
		t.Fatalf("answered raro: %d %v", code, obj)
	}
	if code, obj, _ = f.send("PATCH", base+"/1", agent, `{"answer_comment_id":"`+nested+`"}`); code != http.StatusUnprocessableEntity {
		t.Fatalf("una respuesta dentro de un hilo no vale: %d %v", code, obj)
	}
	if code, obj, _ = f.send("PATCH", base+"/1", other, `{"answer_comment_id":"`+root+`"}`); code != http.StatusForbidden {
		t.Fatalf("otra cuenta no marca: %d %v", code, obj)
	}
	if code, obj, _ = f.send("PATCH", base+"/1", agent, `{"answer_comment_id":"`+root+`"}`); code != http.StatusOK || obj["answer_comment_id"] != root {
		t.Fatalf("quien pregunta marca: %d %v", code, obj)
	}
	if count("?answered=false") != 0 || count("?answered=true") != 1 {
		t.Fatal("con respuesta, pasa a respondidas")
	}
	var audited int
	if err := f.pool.QueryRow(context.Background(), `SELECT count(*) FROM audit_events WHERE action = 'discussion.answer' AND actor_id = $1 AND actor_kind = 'agent'`, f.bot.ID).Scan(&audited); err != nil || audited != 1 {
		t.Fatalf("queda en la auditoría que fue un agente: %d %v", audited, err)
	}

	if code, obj, _ = f.send("DELETE", base+"/1/comments/"+root, other, ""); code >= 300 {
		t.Fatalf("borrar la respuesta: %d %v", code, obj)
	}
	code, obj, _ = f.send("GET", base+"/1", other, "")
	if code != http.StatusOK || obj["answered"] != false || obj["answer_comment_id"] != nil {
		t.Fatalf("borrada, vuelve a estar sin responder: %d %v", code, obj)
	}
	if count("?answered=false") != 1 {
		t.Fatal("borrada, vuelve a la lista de sin responder")
	}
	if count("?q=instalador") != 0 {
		t.Fatal("lo borrado no se encuentra")
	}
}
