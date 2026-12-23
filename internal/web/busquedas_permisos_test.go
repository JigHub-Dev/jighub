package web_test

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"jighub/internal/codesearch/fakejigd"
	"jighub/internal/searchwatch"
)

// noCabeEnJig apunta que en «jig» no cabe ninguna búsqueda guardada: la lista lo nombra solo a quien lo puede leer.
const noCabeEnJig = `INSERT INTO code_search_state (search_id, project_id, tx, seen, primed, cut)
	SELECT cs.id, p.id, 1, '', false, true FROM code_searches cs, projects p WHERE p.slug = 'jig'
	ON CONFLICT (search_id, project_id) DO UPDATE SET cut = true`

// guardadasEnv es «jig» privado, con «otro» ya creado, y una pasada de avisos como si todo fuera nuevo.
func guardadasEnv(t *testing.T) (e *env, sweep func()) {
	t.Helper()
	e = globalEnv(t)
	e.sql(t, `UPDATE projects SET visibility = 'private' WHERE slug = 'jig'`)
	svc := searchwatch.New(e.pool(t), e.q, fakejigd.New(t, busqRepo(0)).Client)
	return e, func() {
		t.Helper()
		e.sql(t, `UPDATE code_search_state SET seen = '', tx = 1 WHERE primed`)
		e.sql(t, `UPDATE code_searches SET checked_at = 'epoch'`)
		if err := svc.Sweep(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
}

const avisosDeJig = `SELECT coalesce(sum(n.count), 0)::int FROM notifications n JOIN projects p ON p.id = n.project_id
	WHERE p.slug = 'jig' AND n.kind = 'busqueda-nueva' AND n.user_id = $1`

func TestBusquedaGuardadaSinSesionNiConToken(t *testing.T) {
	e, _ := guardadasEnv(t)
	tok := e.newToken(t, "lectura", "project.read")
	e.cookie = nil
	for _, hdr := range []map[string]string{nil, {"Authorization": "Bearer " + tok}} {
		if w := e.post(t, "/ajustes/busquedas", url.Values{"q": {"hola"}}, hdr); strings.HasSuffix(w.Header().Get("Location"), "/ajustes/busquedas") {
			t.Errorf("guardó sin sesión: %d", w.Code)
		}
	}
	if w := e.get(t, "/ajustes/busquedas"); w.Code == http.StatusOK {
		t.Errorf("lista sin sesión: %d", w.Code)
	}
	if n := e.cuenta(t, `SELECT count(*) FROM code_searches`); n != 0 {
		t.Errorf("quedaron %d", n)
	}
}

func TestBusquedaGuardadaConAccesoAOtroProyecto(t *testing.T) {
	e, sweep := guardadasEnv(t)
	bea, u := e.conRol(t, "bea", "otro", "maintainer")
	// Ni pidiendo el proyecto por su nombre.
	for _, q := range []string{"hola", "proyecto:equipo/jig hola"} {
		if w := bea.post(t, "/ajustes/busquedas", url.Values{"q": {q}}, nil); w.Code != http.StatusSeeOther {
			t.Fatalf("guardar: %d %s", w.Code, body(w))
		}
	}
	sweep()
	sweep()
	if n := e.cuenta(t, `SELECT count(*) FROM code_search_state s JOIN projects p ON p.id = s.project_id WHERE p.slug = 'jig'`); n != 0 {
		t.Errorf("miró un proyecto que no lee: %d", n)
	}
	if n := e.cuenta(t, avisosDeJig, u.ID); n != 0 {
		t.Errorf("avisa de un proyecto que no lee: %d", n)
	}
	e.sql(t, noCabeEnJig)
	if got := body(bea.get(t, "/ajustes/busquedas")); strings.Contains(got, "No avisa de equipo/jig") {
		t.Error("la lista nombra un proyecto que no lee")
	}
}

// Guardó con acceso: al perderlo no avisa, el aviso ya puesto deja de verse y ni la lista ni volver a guardar nombran el proyecto.
func TestBusquedaGuardadaTrasPerderElAcceso(t *testing.T) {
	e, sweep := guardadasEnv(t)
	cata, u := e.conRol(t, "cata", "jig", "reader") // solo leer basta para guardar y recibir avisos
	guardar := func() {
		t.Helper()
		w := cata.post(t, "/ajustes/busquedas", url.Values{"q": {"hola"}}, nil)
		if w.Code != http.StatusSeeOther {
			t.Fatalf("guardar: %d %s", w.Code, body(w))
		}
		if got := body(cata.follow(t, w, "/ajustes/busquedas")); strings.Contains(got, "No avisa de equipo/jig") {
			t.Error("nombra el proyecto al guardar")
		}
	}
	guardar()
	sweep()
	sweep()
	before := e.cuenta(t, avisosDeJig, u.ID)
	if before == 0 {
		t.Fatal("con acceso debía avisar")
	}
	expect(t, cata.get(t, "/para-mirar"), 200, "en equipo/jig")

	e.sql(t, `DELETE FROM project_roles WHERE user_id = $1`, u.ID)
	if got := body(cata.get(t, "/para-mirar")); strings.Contains(got, "en equipo/jig") {
		t.Error("sigue enseñando el aviso de lo que ya no lee")
	}
	sweep()
	if n := e.cuenta(t, avisosDeJig, u.ID); n != before {
		t.Errorf("avisa de lo que ya no lee: %d, había %d", n, before)
	}
	e.sql(t, noCabeEnJig)
	if got := body(cata.get(t, "/ajustes/busquedas")); strings.Contains(got, "equipo/jig") {
		t.Error("la lista nombra un proyecto que ya no lee")
	}
	guardar()
}
