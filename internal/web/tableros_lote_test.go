package web_test

import (
	"encoding/json"
	"html"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"jighub/internal/store"
)

// Edición en bloque desde un tablero: casillas en la tabla y en las tarjetas, cerrar y cambiar un campo por la web, la misma
// acción por la API, y la regla «al asignar» en los ajustes.
func TestBoardBulkWeb(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	ctx := t.Context()
	const base = "/equipo/tableros/1"
	e.get(t, "/equipo/jig/tronco")
	org, _ := e.q.GetOrgBySlug(ctx, "equipo")
	if _, err := e.q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: "acuario", Name: "acuario", JigdProject: "acuario", Visibility: "internal"}); err != nil {
		t.Fatal(err)
	}
	if w := e.post(t, "/equipo/tableros", url.Values{"titulo": {"Lote"}, "visibilidad": {"internal"}}, nil); w.Code != http.StatusSeeOther {
		t.Fatalf("crear: %d", w.Code)
	}
	for _, p := range []string{"jig", "acuario"} {
		if w := e.post(t, "/equipo/"+p+"/issues", url.Values{"titulo": {"Fallo en " + p}}, nil); w.Code != http.StatusSeeOther {
			t.Fatalf("issue en %s: %d", p, w.Code)
		}
	}
	e.post(t, base+"/items", url.Values{"refs": {"jig#1, acuario#1"}}, nil)
	e.post(t, base+"/items", url.Values{"borrador": {"Una idea"}}, nil)

	page := body(e.get(t, base))
	ids := []string{}
	for _, m := range regexp.MustCompile(`name="i" value="([0-9a-f-]{36})"`).FindAllStringSubmatch(page, -1) {
		ids = append(ids, m[1])
	}
	if len(ids) != 3 || !strings.Contains(page, `id="tb-lote"`) || !strings.Contains(page, "data-tb-todos") {
		t.Fatalf("la tabla no deja marcar: %d ids", len(ids))
	}
	views := viewTabs(page)
	cards := html.UnescapeString(body(e.get(t, base+"?v="+views[1][1])))
	if !strings.Contains(cards, `"marca":true`) || !strings.Contains(cards, `id="tb-lote"`) {
		t.Fatal("las tarjetas no dejan marcar")
	}

	lote := func(f url.Values) {
		t.Helper()
		f["i"] = ids
		if w := e.post(t, base+"/lote", f, nil); w.Code != http.StatusSeeOther {
			t.Fatalf("lote %v: %d", f.Get("accion"), w.Code)
		}
	}
	lote(url.Values{"accion": {"close"}})
	if n := e.cuenta(t, `SELECT count(*) FROM issues WHERE state = 'closed'`); n != 2 {
		t.Fatalf("cerrados: %d", n)
	}
	field := regexp.MustCompile(`value="campo-([0-9a-f-]{36})"`).FindStringSubmatch(page)
	if field == nil {
		t.Fatal("falta el campo Estado en la barra")
	}
	lote(url.Values{"accion": {"campo-" + field[1]}, "v-" + field[1]: {""}})
	if n := e.cuenta(t, `SELECT count(*) FROM board_values`); n != 0 {
		t.Fatalf("valores sin quitar: %d", n)
	}
	// Sin sesión no se cambia nada.
	if w := e.post(t, base+"/lote", url.Values{"i": ids, "accion": {"reopen"}}, map[string]string{"anon": "1"}); w.Code == http.StatusOK {
		t.Fatalf("anónimo: %d", w.Code)
	}
	if n := e.cuenta(t, `SELECT count(*) FROM issues WHERE state = 'closed'`); n != 2 {
		t.Fatalf("el anónimo reabrió: %d", n)
	}

	// La misma acción por la API.
	tok := tokenRe.FindString(expect(t, e.cpost(t, "/ajustes/tokens", url.Values{"nombre": {"CLI"}, "dias": {"30"},
		"permiso": {"project.read", "project.land", "org.read", "org.project.create"}, "alcance": {"todos"}}), 200, "Token «CLI»"))
	in, _ := json.Marshal(map[string]any{"items": ids, "action": "reopen"})
	r := httptest.NewRequest(http.MethodPost, "http://localhost:8080/api/v1/orgs/equipo/boards/1/items/bulk", strings.NewReader(string(in)))
	r.Header.Set("Authorization", "Bearer "+tok)
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, r)
	var out struct {
		Changed int `json:"changed"`
		Failed  []struct {
			Ref, Error string
		} `json:"failed"`
	}
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &out) != nil || out.Changed != 2 || len(out.Failed) != 1 {
		t.Fatalf("API: %d %s", w.Code, w.Body.String())
	}

	if !strings.Contains(body(e.get(t, base+"/ajustes")), "Cuando se asigna un issue abierto") {
		t.Fatal("los ajustes ofrecen la regla «al asignar»")
	}
}
