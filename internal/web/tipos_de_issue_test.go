package web_test

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// Definir tipos es de quien administra la organización y ponerlos, de quien pone etiquetas; los nombres que ningún issue usa
// no se ven desde fuera. docs/diseno/TIPOS-DE-ISSUE.md.
func TestTiposDeIssuePermisosYVisibilidad(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	e.get(t, "/equipo/jig/tronco")
	const page = "/orgs/equipo/tipos-de-issue"
	const base = "/equipo/jig/issues"

	expect(t, e.get(t, page), http.StatusOK, "Error", "Función", "Tarea")
	if w := e.cpost(t, page, url.Values{"nombre": {"Zanjado"}, "color": {"6b7280"}}); w.Code != http.StatusSeeOther {
		t.Fatalf("crear tipo: %d", w.Code)
	}
	for _, titulo := range []string{"Primero con clase", "Segundo suelto"} {
		if w := e.post(t, base, url.Values{"titulo": {titulo}, "plantilla": {"-"}}, nil); w.Code != http.StatusSeeOther {
			t.Fatalf("crear: %d", w.Code)
		}
	}
	if w := e.post(t, base+"/1/tipo", url.Values{"tipo_issue": {"Error"}}, nil); w.Code != http.StatusSeeOther {
		t.Fatalf("poner tipo: %d", w.Code)
	}
	b := body(e.get(t, base+"?q="+url.QueryEscape("tipo:error")))
	if !strings.Contains(b, "Primero con clase") || strings.Contains(b, "Segundo suelto") {
		t.Error("tipo:error no filtra")
	}
	b = body(e.get(t, base+"?q="+url.QueryEscape("tipo:ninguno")))
	if strings.Contains(b, "Primero con clase") || !strings.Contains(b, "Segundo suelto") {
		t.Error("tipo:ninguno no filtra")
	}

	// Sin rol en la organización: ni se define, ni se pone, ni se ven los tipos sin usar.
	e.addUser(t, "nina", "", false)
	e.cookie = e.loginAs(t, "nina")
	if w := e.get(t, page); w.Code == http.StatusOK {
		t.Error("la página de tipos se abre sin administrar la organización")
	}
	e.cpost(t, page, url.Values{"nombre": {"Colado"}, "color": {"6b7280"}})
	if n := e.cuenta(t, `SELECT count(*) FROM issue_types WHERE name = 'Colado'`); n != 0 {
		t.Error("creó un tipo sin administrar la organización")
	}
	e.cpost(t, base+"/1/tipo", url.Values{"tipo_issue": {""}})
	if n := e.cuenta(t, `SELECT count(*) FROM issues WHERE type_id IS NOT NULL`); n != 1 {
		t.Error("cambió el tipo sin poder poner etiquetas")
	}
	for _, path := range []string{base, base + "/1", base + "/nuevo?plantilla=-"} {
		if strings.Contains(body(e.get(t, path)), "Zanjado") {
			t.Errorf("%s enseña un tipo que ningún issue usa", path)
		}
		if strings.Contains(body(e.anon(t, path)), "Zanjado") {
			t.Errorf("%s sin sesión enseña un tipo que ningún issue usa", path)
		}
	}
}
