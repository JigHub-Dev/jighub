package web_test

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// Los canales de discusiones, anuncios y actividad traen solo lo que ve quien no ha entrado.
func TestCanalesDeDiscusionesYDeLaOrganizacion(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	anon := &env{h: e.h, q: e.q}
	p := proyectoJig(t, e)
	e.sql(t, `UPDATE projects SET visibility = 'public' WHERE id = $1`, p)
	e.sql(t, `INSERT INTO org_discussions (org_id, project_id) SELECT org_id, id FROM projects WHERE id = $1`, p)
	for _, d := range [][2]string{{"general", "Charla abierta"}, {"anuncios", "Sale la primera"}} {
		expect(t, e.cpost(t, "/equipo/jig/discusiones", url.Values{"categoria": {d[0]}, "titulo": {d[1]}, "texto": {"Texto."}}), http.StatusSeeOther)
	}
	const (
		all       = "/equipo/jig/discusiones.atom"
		announced = "/equipo/jig/discusiones.atom?categoria=anuncios"
		orgNews   = "/orgs/equipo/anuncios.atom"
		activity  = "/orgs/equipo/actividad.atom"
	)
	without := func(path, title string) {
		t.Helper()
		if b := anon.get(t, path).Body.String(); strings.Contains(b, title) {
			t.Errorf("%s trae «%s»", path, title)
		}
	}
	expect(t, anon.get(t, all), http.StatusOK, "Charla abierta", "Sale la primera")
	expect(t, anon.get(t, announced), http.StatusOK, "Sale la primera")
	without(announced, "Charla abierta")
	expect(t, anon.get(t, "/equipo/jig/discusiones.atom?categoria=no-existe"), http.StatusNotFound)
	expect(t, anon.get(t, orgNews), http.StatusOK, "Sale la primera", "/equipo/jig/discusiones/2")
	without(orgNews, "Charla abierta")
	expect(t, anon.get(t, activity), http.StatusOK, "Charla abierta", "Sale la primera", "/equipo/jig/discusiones/1")
	expect(t, anon.get(t, "/equipo"), http.StatusOK, `href="/orgs/equipo/actividad.atom"`)

	// Oculta: ni el título.
	e.sql(t, `UPDATE discussions SET hidden = true WHERE project_id = $1 AND number = 1`, p)
	for _, path := range []string{all, activity} {
		without(path, "Charla abierta")
	}

	// Sección apagada.
	e.sql(t, `UPDATE projects SET discussions_on = false WHERE id = $1`, p)
	expect(t, anon.get(t, all), http.StatusNotFound)
	expect(t, anon.get(t, orgNews), http.StatusNotFound)
	without(activity, "Sale la primera")
	e.sql(t, `UPDATE projects SET discussions_on = true WHERE id = $1`, p)

	// Privado: ni con la sesión de quien lo mantiene.
	e.sql(t, `UPDATE projects SET visibility = 'private' WHERE id = $1`, p)
	expect(t, e.get(t, all), http.StatusNotFound)
	expect(t, e.get(t, orgNews), http.StatusNotFound)
	if b := e.get(t, activity).Body.String(); strings.Contains(b, "Sale la primera") {
		t.Error("la actividad trae lo de un proyecto privado")
	}
	e.sql(t, `UPDATE projects SET visibility = 'public' WHERE id = $1`, p)

	// Sin visitas sin cuenta no hay canales.
	e.sql(t, `INSERT INTO instance_settings (key, value) VALUES ('modo_privado', 'true')`)
	for _, path := range []string{all, orgNews, activity, "/u/ana.atom"} {
		if w := anon.get(t, path); w.Code == http.StatusOK {
			t.Errorf("%s se ve sin cuenta en modo privado", path)
		}
		expect(t, e.get(t, path), http.StatusNotFound)
	}
}
