package web_test

import (
	"context"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
)

func TestCitarYAbrirIssueDesdeUnComentario(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	base := "/equipo/jig/cambio/2"
	e.post(t, base+"/comentarios", url.Values{"body": {"Primera\n\n```suggestion\nx := 1\n```"}}, nil)
	b := body(e.get(t, base))
	m := regexp.MustCompile(`data-citar="/equipo/jig/comentarios/([0-9a-f-]{36})/cita"`).FindStringSubmatch(b)
	if m == nil {
		t.Fatal("sin «Citar en la respuesta»")
	}
	id := m[1]
	mustContain(t, "menú", b, `data-copiar="`+base+"#c-"+id+`"`, `href="/equipo/jig/issues/nuevo?desde=`+id+`"`)

	w := e.get(t, "/equipo/jig/comentarios/"+id+"/cita")
	if got := body(w); got != "> Primera\n>\n> ```\n> x := 1\n> ```\n" {
		t.Fatalf("cita: %d %q", w.Code, got)
	}
	expect(t, e.get(t, "/equipo/jig/issues/nuevo?desde="+id), http.StatusOK,
		"&gt; Primera", "Sale de un comentario de @ana en @2", base+"#c-"+id)

	// La cita sigue a la sección del comentario: con los issues apagados, la de un comentario suyo no está.
	expect(t, e.cpost(t, "/equipo/jig/issues", url.Values{"titulo": {"Aviso"}, "body": {"Detalle."}}), http.StatusSeeOther)
	e.post(t, "/equipo/jig/issues/1/comentarios", url.Values{"body": {"Segunda"}}, nil)
	var enIssue string
	if err := e.pl.QueryRow(context.Background(), `SELECT id::text FROM conv_comments WHERE body = 'Segunda'`).Scan(&enIssue); err != nil {
		t.Fatal(err)
	}
	expect(t, e.get(t, "/equipo/jig/comentarios/"+enIssue+"/cita"), http.StatusOK, "Segunda")
	e.sql(t, `UPDATE projects SET issues_off = true`)
	if w := e.get(t, "/equipo/jig/comentarios/"+enIssue+"/cita"); w.Code != http.StatusNotFound || strings.Contains(body(w), "Segunda") {
		t.Errorf("cita con los issues apagados: %d", w.Code)
	}
	e.sql(t, `UPDATE projects SET issues_off = false`)

	// Borrado ya no se repite por ningún lado.
	e.post(t, "/equipo/jig/comentarios/"+id+"/borrar", url.Values{"volver": {base}}, nil)
	for _, p := range []string{"/equipo/jig/comentarios/" + id + "/cita", "/equipo/jig/issues/nuevo?desde=" + id} {
		if w := e.get(t, p); w.Code != http.StatusNotFound || strings.Contains(body(w), "Primera") {
			t.Errorf("%s: %d", p, w.Code)
		}
	}
}
