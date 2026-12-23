package web_test

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// «Para después» es de quien guarda: sale en su lista y no en la de otra cuenta, y lo oculto o lo que ya no puede leer no sale.
func TestGuardarDiscusionParaDespues(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	ana := e.cookie
	p := proyectoJig(t, e)
	e.sql(t, `UPDATE projects SET visibility = 'internal' WHERE id = $1`, p)
	luis := e.addUser(t, "luis", "reader", false)
	e.sessionFor(t, luis.ID)
	deLuis := e.cookie
	e.cookie = ana
	const base, title, list, save = "/equipo/jig/discusiones/1", "Cómo cortamos las versiones", "/avisos/para-despues", "/equipo/jig/para-despues"

	if w := e.post(t, "/equipo/jig/discusiones", url.Values{"categoria": {"general"}, "titulo": {title}, "texto": {"Propongo una al mes."}}, nil); w.Code != http.StatusSeeOther {
		t.Fatalf("abrir: %d %s", w.Code, body(w))
	}
	e.cookie = deLuis
	do := func(action string) int {
		t.Helper()
		return e.post(t, save, url.Values{"discusion": {"1"}, "accion": {action}}, nil).Code
	}
	listed := func() bool {
		t.Helper()
		return strings.Contains(body(e.get(t, list)), title)
	}

	if listed() {
		t.Fatal("sale sin guardarla")
	}
	for range 2 { // guardar dos veces es guardar una
		if code := do("guardar"); code != http.StatusSeeOther {
			t.Fatalf("guardar: %d", code)
		}
	}
	if n := e.cuenta(t, `SELECT count(*) FROM saved_later`); n != 1 {
		t.Fatalf("guardadas: %d", n)
	}
	if !listed() || !strings.Contains(body(e.get(t, base)), "Quitar de «Para después»") {
		t.Fatal("guardada y no se ve")
	}
	e.cookie = ana
	if listed() {
		t.Fatal("otra cuenta la ve en su lista")
	}

	e.cookie = deLuis
	e.sql(t, `UPDATE discussions SET hidden = true WHERE project_id = $1`, p)
	if listed() {
		t.Fatal("una oculta sale en la lista")
	}
	if code := do("guardar"); code != http.StatusNotFound {
		t.Fatalf("guardar una oculta: %d", code)
	}
	e.sql(t, `UPDATE discussions SET hidden = false WHERE project_id = $1`, p)
	e.sql(t, `UPDATE projects SET discussions_on = false WHERE id = $1`, p)
	if listed() {
		t.Fatal("con las discusiones apagadas sale en la lista")
	}
	e.sql(t, `UPDATE projects SET discussions_on = true, visibility = 'private' WHERE id = $1`, p)
	if listed() {
		t.Fatal("sale lo de un proyecto que ya no puede leer")
	}
	e.sql(t, `UPDATE projects SET visibility = 'internal' WHERE id = $1`, p)

	if code := do("quitar"); code != http.StatusSeeOther {
		t.Fatalf("quitar: %d", code)
	}
	if listed() || e.cuenta(t, `SELECT count(*) FROM saved_later`) != 0 {
		t.Fatal("quitada y sigue")
	}
}

// Una página de la wiki guardada se sigue por su identificador y sale de la lista al borrarla.
func TestGuardarPaginaParaDespues(t *testing.T) {
	w := newWikiEnv(t)
	w.create(t, "Alfa", "a", "")
	save := strings.TrimSuffix(wikiBase, "/wiki") + "/para-despues"
	const list = "/avisos/para-despues"

	expect(t, w.as(w.ana).cpost(t, save, url.Values{"pagina": {"alfa"}, "accion": {"guardar"}}), http.StatusSeeOther)
	expect(t, w.as(w.ana).get(t, list), http.StatusOK, wikiBase+"/alfa")
	expect(t, w.as(w.ana).cpost(t, save, url.Values{"pagina": {"no-existe"}, "accion": {"guardar"}}), http.StatusNotFound)
	w.sql(t, `UPDATE wiki_pages SET deleted_at = now()`)
	if strings.Contains(expect(t, w.as(w.ana).get(t, list), http.StatusOK), wikiBase+"/alfa") {
		t.Error("una borrada sale en la lista")
	}
	expect(t, w.as(w.ana).cpost(t, save, url.Values{"pagina": {"alfa"}, "accion": {"quitar"}}), http.StatusSeeOther)
}
