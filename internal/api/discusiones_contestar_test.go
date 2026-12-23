package api_test

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"jighub/internal/authz"
)

// Quien contesta preguntas ajenas y topa con un «no» lee en él lo que sí puede hacer.
func TestAPIContestarPreguntasAjenasDiceElPasoSiguiente(t *testing.T) {
	f := setup(t)
	f.withIssues()
	f.withCommunity()
	const base = "/api/v1/projects/acme/abierto/discussions"
	asks := f.token(t, f.bot, f.ana, authz.ProjectRead, authz.ProjectComment)
	answers := f.token(t, f.beto, f.beto, authz.ProjectRead, authz.ProjectComment)

	if code, obj, _ := f.send("POST", base, asks, `{"category":"preguntas","title":"¿Cómo se instala?","body":"Pregunto."}`); code != http.StatusCreated {
		t.Fatalf("abrir: %d %v", code, obj)
	}
	code, obj, _ := f.send("POST", base+"/1/comments", answers, `{"body":"Con el instalador."}`)
	if code != http.StatusCreated {
		t.Fatalf("responder: %d %v", code, obj)
	}
	root, _ := obj["id"].(string)
	_, obj, _ = f.send("POST", base+"/1/comments", answers, `{"body":"Y reinicia.","thread_id":"`+root+`"}`)
	nested, _ := obj["id"].(string)

	for _, c := range []struct {
		method, path, body string
		code               int
		says               string
	}{
		{"POST", base + "/1/comments", `{"body":"Más.","thread_id":"` + nested + `"}`, http.StatusUnprocessableEntity, "comentario directo"},
		{"PATCH", base + "/1", `{"answer_comment_id":"` + root + `"}`, http.StatusForbidden, "como comentario"},
		{"PATCH", base + "/1", `{"state":"cerrada","state_reason":"resolved"}`, http.StatusForbidden, "duplicada o resuelta"},
	} {
		if code, obj, _ := f.send(c.method, c.path, answers, c.body); code != c.code || !strings.Contains(fmt.Sprint(obj), c.says) {
			t.Errorf("%s %s %s: %d %v", c.method, c.path, c.body, code, obj)
		}
	}
}
