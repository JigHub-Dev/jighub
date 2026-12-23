package terminal

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestEsperarLoDelEnjambre(t *testing.T) {
	respuestas := map[string]string{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if s, ok := respuestas[r.URL.Path]; ok {
			_, _ = io.WriteString(w, s)
			return
		}
		w.WriteHeader(http.StatusForbidden)
		_, _ = io.WriteString(w, `{"error":{"code":"forbidden","message":"Es de los miembros."}}`)
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)
	const base = "/api/v1/projects/o/p"
	respuestas[base+"/verification"] = `{"enabled":true,"status":"red","green":{"tx":3},"incident":{"tests":["TestX"]}}`
	respuestas[base+"/approvals"] = `{"data":[{"id":"A1","state":"landed","tx":9},{"id":"A2","state":"rejected"},{"id":"A3","state":"pending"}]}`
	respuestas[base+"/queue"] = `{"data":[{"number":3,"title":"Arreglar","priority":"alta"}]}`
	respuestas[base+"/issues/1/plan"] = `{"number":1,"total":2,"done":1,"pending":1,"tasks":[{"number":2,"state":"done"},{"number":4,"state":"pending"}]}`

	respuestas[base+"/issues/5"] = `{"number":5,"state":"closed","state_reason":"resolved","closed_by_tx":8}`
	respuestas[base+"/issues/6"] = `{"number":6,"state":"closed","state_reason":"not_planned"}`

	for _, c := range []struct {
		args []string
		code int
		dice string
	}{
		{[]string{"verde", "o/p", "--max", "1ns"}, salidaPlazo, "vuelva a verde"},
		{[]string{"verde", "o/p", "--completo"}, salidaUso, "@N"},
		{[]string{"retenido", "o/p", "A1"}, salidaBien, "@9"},
		{[]string{"retenido", "o/p", "A2"}, salidaRechazo, "rechazaron"},
		{[]string{"retenido", "o/p", "A3", "--max", "1ns"}, salidaPlazo, "apruebe"},
		{[]string{"retenido", "o/p", "../x"}, salidaUso, "A3"},
		{[]string{"cola", "o/p"}, salidaBien, "--desde q:3"},
		{[]string{"cola", "o/p", "--desde", "q:3", "--max", "1ns"}, salidaPlazo, "--desde q:3"},
		{[]string{"cola", "o/p", "--desde", "t:1"}, salidaUso, "--desde"},
		{[]string{"plan", "o/p", "1", "--desde", "t:"}, salidaBien, "#2 hecha"},
		{[]string{"plan", "o/p", "1", "--max", "1ns"}, salidaPlazo, "--desde t:2h"},
		{[]string{"cola", "ajeno/p"}, salidaPermiso, "miembros"},
		{[]string{"plan", "ajeno/p", "1"}, salidaPermiso, "miembros"},
		{[]string{"issue", "o/p", "5"}, salidaBien, "@8"},
		{[]string{"issue", "o/p", "6"}, salidaRechazo, "sin hacerse"},
	} {
		code, out, errs := correr(dir, append([]string{"esperar"}, c.args...)...)
		if code != c.code || !strings.Contains(out+errs, c.dice) {
			t.Errorf("%v: %d, quería %d con %q: %s %s", c.args, code, c.code, c.dice, out, errs)
		}
	}
}

// Las esperas de siempre dicen en --json por qué acabaron, sin cambiar lo que ya devolvían, y en un proyecto archivado no
// esperan lo que ya no puede pasar.
func TestEsperarDiceElMotivoYElArchivado(t *testing.T) {
	respuestas := map[string]string{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, respuestas[r.URL.Path])
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)
	const base = "/api/v1/projects/o/p"
	respuestas[base+"/issues/6"] = `{"number":6,"state":"closed","state_reason":"not_planned"}`
	respuestas[base+"/issues/7"] = `{"number":7,"state":"open"}`
	respuestas[base+"/changes/3/checks"] = `{"data":[{"name":"ci","state":"success"}],"next_cursor":null}`
	respuestas[base+"/what-can-i-do"] = `{"archived":true}`

	for _, c := range []struct {
		args []string
		code int
		dice []string
	}{
		{[]string{"issue", "o/p", "6", "--json"}, salidaRechazo, []string{`"reason": "closed_unresolved"`, `"outcome": "failed"`, `"state_reason": "not_planned"`}},
		{[]string{"cambio", "o/p", "@3", "--json"}, salidaBien, []string{`"reason": "checks_passed"`, `"outcome": "done"`, `"name": "ci"`}},
		{[]string{"issue", "o/p", "7", "--json"}, salidaRechazo, []string{`"reason": "project_archived"`, `"outcome": "failed"`}},
	} {
		code, out, errs := correr(dir, append([]string{"esperar"}, c.args...)...)
		if code != c.code {
			t.Errorf("%v: %d, quería %d: %s %s", c.args, code, c.code, out, errs)
		}
		for _, d := range c.dice {
			if !strings.Contains(out, d) {
				t.Errorf("%v: falta %q en:\n%s", c.args, d, out)
			}
		}
	}
}
