package web_test

import (
	"net/url"
	"strings"
	"testing"
)

// Por la web: quien no hace triaje no crea ni toca los compartidos, y el filtro de otra persona no existe.
func TestFiltrosGuardadosEnLaWeb(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	base := "/equipo/jig/filtros"

	e.post(t, base, url.Values{"q": {"is:open"}, "nombre": {"Abiertos del equipo"}, "compartido": {"1"}, "fijar": {"1"}}, nil)
	e.post(t, base, url.Values{"q": {"is:open asignado:yo"}, "nombre": {"Solo de Ana"}, "fijar": {"1"}}, nil)
	if n := e.cuenta(t, `SELECT count(*) FROM issue_filters`); n != 2 {
		t.Fatalf("filtros guardados: %d", n)
	}
	var shared, own string
	for name, id := range map[string]*string{"Abiertos del equipo": &shared, "Solo de Ana": &own} {
		if err := e.pl.QueryRow(t.Context(), `SELECT id::text FROM issue_filters WHERE name = $1`, name).Scan(id); err != nil {
			t.Fatal(err)
		}
	}
	expect(t, e.get(t, base), 200, "Abiertos del equipo", "Solo de Ana")

	// En un proyecto privado, ser lector de la organización no basta para verlo.
	if _, err := e.pl.Exec(t.Context(), `UPDATE projects SET visibility = 'internal'`); err != nil {
		t.Fatal(err)
	}
	e.addUser(t, "beto", "reader", false)
	e.cookie = e.loginAs(t, "beto")
	page := expect(t, e.get(t, base), 200, "Abiertos del equipo")
	for _, no := range []string{"Solo de Ana", base + "/" + shared + "/borrar", base + "/" + shared + "/editar"} {
		if strings.Contains(page, no) {
			t.Errorf("quien solo lee no debería ver %q", no)
		}
	}
	e.post(t, base, url.Values{"q": {"is:open"}, "nombre": {"de beto para todos"}, "compartido": {"1"}}, nil)
	e.post(t, base+"/"+shared+"/borrar", url.Values{}, nil)
	e.post(t, base+"/"+shared+"/editar", url.Values{"nombre": {"cambiado"}, "q": {"is:closed"}}, nil)
	e.post(t, base+"/"+own+"/borrar", url.Values{}, nil)
	e.post(t, base+"/"+own+"/aviso", url.Values{"accion": {"activar"}}, nil)
	for query, want := range map[string]int{
		`SELECT count(*) FROM issue_filters`:                                                      2,
		`SELECT count(*) FROM issue_filters WHERE name IN ('Abiertos del equipo', 'Solo de Ana')`: 2,
		`SELECT count(*) FROM issue_filter_alerts`:                                                0,
	} {
		if n := e.cuenta(t, query); n != want {
			t.Errorf("%s = %d, se esperaba %d", query, n, want)
		}
	}
	e.post(t, base+"/"+shared+"/aviso", url.Values{"accion": {"activar"}}, nil)
	if n := e.cuenta(t, `SELECT count(*) FROM issue_filter_alerts`); n != 1 {
		t.Errorf("el aviso de un compartido lo enciende quien lee el proyecto: %d", n)
	}
}
