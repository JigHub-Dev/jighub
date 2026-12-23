package web_test

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// «Marcar todo como leído» quita los «nuevos» de la lista a quien lo pulsa.
func TestDiscusionesMarcarTodoLeido(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	ana := e.cookie
	p := proyectoJig(t, e)
	e.sql(t, `UPDATE projects SET visibility = 'internal' WHERE id = $1`, p)
	luis := e.addUser(t, "luis", "reader", false)
	e.sessionFor(t, luis.ID)
	deLuis := e.cookie
	e.cookie = ana
	const list, base = "/equipo/jig/discusiones", "/equipo/jig/discusiones/1"
	const boton = "Marcar todo como leído"

	if w := e.post(t, list, url.Values{"categoria": {"general"}, "titulo": {"Cómo cortamos las versiones"}, "texto": {"Propongo una al mes."}}, nil); w.Code != http.StatusSeeOther {
		t.Fatalf("abrir: %d %s", w.Code, body(w))
	}
	e.cookie = deLuis
	e.get(t, base)
	if html := body(e.get(t, list)); strings.Contains(html, boton) {
		t.Fatal("sin nada nuevo no se ofrece")
	}
	e.cookie = ana
	if w := e.post(t, base+"/comentarios", url.Values{"body": {"Otra idea."}}, nil); w.Code != http.StatusSeeOther {
		t.Fatalf("comentar: %d %s", w.Code, body(w))
	}
	e.cookie = deLuis
	if html := body(e.get(t, list)); !strings.Contains(html, "1 nuevo") || !strings.Contains(html, boton) {
		t.Fatal("la lista no señala lo nuevo")
	}
	if w := e.post(t, "/equipo/jig/discusiones-leidas", url.Values{}, nil); w.Code != http.StatusSeeOther {
		t.Fatalf("marcar: %d %s", w.Code, body(w))
	}
	if html := body(e.get(t, list)); strings.Contains(html, "1 nuevo") || strings.Contains(html, boton) {
		t.Fatal("sigue señalando lo ya marcado")
	}
}
