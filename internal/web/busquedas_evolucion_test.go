package web_test

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// La evolución: se anota el recuento con su @N, con meta avisa cuando sube, se puede contar hacia atrás, y solo la ve quien la
// guardó y de lo que puede leer al mirarla.
func TestEvolucionDeUnaBusquedaGuardada(t *testing.T) {
	e, sweep := guardadasEnv(t)
	cata, u := e.conRol(t, "cata", "jig", "reader")
	save := func(q string) string {
		t.Helper()
		if w := cata.post(t, "/ajustes/busquedas", url.Values{"q": {q}}, nil); w.Code != http.StatusSeeOther {
			t.Fatalf("guardar: %d %s", w.Code, body(w))
		}
		var id string
		if err := e.pl.QueryRow(t.Context(), `SELECT id::text FROM code_searches WHERE user_id = $1 AND query = $2`, u.ID, q).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	id := save("hola")
	page := "/ajustes/busquedas/" + id
	sweep()
	const points = `SELECT count(*) FROM code_search_counts c JOIN projects p ON p.id = c.project_id WHERE p.slug = 'jig' AND c.search_id = $1`
	if n := e.cuenta(t, points, id); n != 1 {
		t.Fatalf("puntos: %d", n)
	}
	sweep() // la misma cifra no añade otro punto
	if n := e.cuenta(t, points, id); n != 1 {
		t.Fatalf("puntos sin cambios: %d", n)
	}
	expect(t, cata.get(t, "/ajustes/busquedas"), 200, page+`"`)
	expect(t, cata.get(t, page), 200, "equipo/jig", "<svg", "mirado hasta @2")
	expect(t, cata.get(t, page+"/evolucion.csv"), 200, "proyecto,cambio,anotado,lineas,archivos,parcial", "equipo/jig,2,")

	if w := cata.post(t, page+"/meta", url.Values{"meta": {"-1"}}, nil); w.Code != http.StatusUnprocessableEntity {
		t.Errorf("meta negativa: %d", w.Code)
	}
	if w := cata.post(t, page+"/meta", url.Values{"meta": {"0"}}, nil); w.Code != http.StatusSeeOther {
		t.Fatalf("meta: %d %s", w.Code, body(w))
	}
	e.sql(t, `UPDATE code_search_counts SET lines = 0, files = 0`) // como si antes no hubiera ninguna
	sweep()
	if n := e.cuenta(t, `SELECT count(*) FROM notifications WHERE user_id = $1 AND title LIKE '%sube de 0 a %'`, u.ID); n != 1 {
		t.Errorf("aviso de subida: %d", n)
	}

	// Hacia atrás: solo ceñida a un proyecto.
	if w := cata.post(t, page+"/muestra", nil, nil); w.Code != http.StatusUnprocessableEntity {
		t.Errorf("muestra sin proyecto: %d", w.Code)
	}
	one := save("proyecto:equipo/jig hola")
	sweep()
	if w := cata.post(t, "/ajustes/busquedas/"+one+"/muestra", url.Values{"desde": {"1"}}, nil); w.Code != http.StatusSeeOther {
		t.Fatalf("muestra: %d %s", w.Code, body(w))
	}
	sweep()
	if n := e.cuenta(t, `SELECT count(*) FROM code_search_counts WHERE search_id = $1 AND tx = 1`, one); n != 1 {
		t.Errorf("punto hacia atrás: %d", n)
	}
	if n := e.cuenta(t, `SELECT cardinality(sample) FROM code_searches WHERE id = $1`, one); n != 0 {
		t.Errorf("quedan %d por contar", n)
	}

	// La de otra persona no existe, ni para quien administra.
	for _, path := range []string{page, page + "/evolucion.csv"} {
		if w := e.get(t, path); w.Code != http.StatusNotFound {
			t.Errorf("%s de otra persona: %d", path, w.Code)
		}
	}
	if w := e.post(t, page+"/meta", url.Values{"meta": {"9"}}, nil); w.Code != http.StatusNotFound {
		t.Errorf("meta de otra persona: %d", w.Code)
	}

	// Sin acceso al proyecto, ni cifras.
	e.sql(t, `DELETE FROM project_roles WHERE user_id = $1`, u.ID)
	for _, path := range []string{page, page + "/evolucion.csv", "/ajustes/busquedas/" + one} {
		w := cata.get(t, path)
		if got := body(w); w.Code != http.StatusOK || strings.Contains(got, "equipo/jig,") || strings.Contains(got, "mirado hasta") {
			t.Errorf("%s tras perder el acceso: %d %s", path, w.Code, got)
		}
	}
}
