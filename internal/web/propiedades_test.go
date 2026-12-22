package web_test

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// Con el valor por omisión nacen los nuevos; la lista señala a quién le falta una obligatoria y filtra por «sin valor», solo
// entre los proyectos que quien mira puede leer.
func TestPropiedadesObligatoriasEnLaLista(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	e.get(t, "/equipo/jig/tronco")
	const defs = "/orgs/equipo/propiedades"
	const projects = "/orgs/equipo/proyectos"
	const settings = "/equipo/jig/ajustes/propiedades"

	if w := e.cpost(t, defs, url.Values{"nombre": {"zona"}, "clase": {"text"}, "obligatoria": {"on"}}); w.Code != http.StatusSeeOther {
		t.Fatalf("crear: %d", w.Code)
	}
	var id string
	if err := e.pl.QueryRow(context.Background(), `SELECT id::text FROM org_properties WHERE name = 'zona' AND required`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	// U+2063 es lo que manda la opción «Sin valor».
	unset := projects + "?prop-" + id + "=" + url.QueryEscape("\u2063")
	if b := body(e.get(t, projects)); !strings.Contains(b, "Falta: zona") {
		t.Error("la lista no señala al que no la tiene")
	}
	if b := body(e.get(t, unset)); strings.Contains(b, "Ningún proyecto con esos valores") || !strings.Contains(b, "Falta: zona") {
		t.Error("el filtro sin valor no encuentra el proyecto")
	}

	// Quien no puede leer el proyecto no sabe que le falta.
	e.sql(t, `UPDATE projects SET visibility = 'private' WHERE slug = 'jig'`)
	e.addUser(t, "leo", "reader", false)
	admin := e.cookie
	e.cookie = e.loginAs(t, "leo")
	for _, path := range []string{projects, unset} {
		if strings.Contains(body(e.get(t, path)), "Falta: zona") {
			t.Errorf("%s señala un proyecto que no puede leer", path)
		}
	}

	e.cookie = admin
	e.cpost(t, settings, url.Values{"prop-" + id: {"sur"}})
	if b := body(e.get(t, unset)); !strings.Contains(b, "Ningún proyecto con esos valores") {
		t.Error("el que ya la tiene sale en sin valor")
	}
	e.cpost(t, settings, url.Values{"prop-" + id: {""}})
	if n := e.cuenta(t, `SELECT count(*) FROM project_property_values WHERE value = 'sur'`); n != 1 {
		t.Error("se dejó vacía una obligatoria")
	}

	// Editar la definición con su valor por omisión.
	if w := e.cpost(t, defs+"/"+id+"/editar", url.Values{"nombre": {"zona"}, "omision": {"norte"}}); w.Code != http.StatusSeeOther {
		t.Fatalf("editar: %d", w.Code)
	}
	if n := e.cuenta(t, `SELECT count(*) FROM org_properties WHERE default_value = 'norte' AND NOT required`); n != 1 {
		t.Error("no guardó el valor por omisión o la casilla")
	}
}

// Definir es de quien es dueño de la organización, poner valores de quien administra el proyecto y es de ella, y quien no es de
// la organización no ve nada, ni en un proyecto público. docs/diseno/propiedades-de-proyecto.md.
func TestPropiedadesPermisosYVisibilidad(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	e.get(t, "/equipo/jig/tronco")
	const defs = "/orgs/equipo/propiedades"
	const projects = "/orgs/equipo/proyectos"
	const settings = "/equipo/jig/ajustes/propiedades"

	if w := e.cpost(t, defs, url.Values{"nombre": {"equipo"}, "clase": {"text"}}); w.Code != http.StatusSeeOther {
		t.Fatalf("crear: %d", w.Code)
	}
	var id string
	if err := e.pl.QueryRow(context.Background(), `SELECT id::text FROM org_properties WHERE name = 'equipo'`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	if w := e.cpost(t, settings, url.Values{"prop-" + id: {"<b>pagos</b>"}}); w.Code != http.StatusSeeOther {
		t.Fatalf("poner: %d", w.Code)
	}
	list := body(e.get(t, projects))
	if !strings.Contains(list, "equipo: &lt;b&gt;pagos&lt;/b&gt;") || strings.Contains(list, "<b>pagos</b>") {
		t.Error("la lista enseña el valor, escapado")
	}
	if b := body(e.get(t, projects+"?prop-"+id+"="+url.QueryEscape("otra"))); !strings.Contains(b, "Ningún proyecto con esos valores") {
		t.Error("el filtro no filtra")
	}
	if b := body(e.get(t, projects+"?prop-"+id+"="+url.QueryEscape("<B>PAGOS</B>"))); strings.Contains(b, "Ningún proyecto con esos valores") {
		t.Error("el filtro no encuentra el proyecto")
	}

	// Un lector de la organización no ve el valor de un proyecto privado, ni como sugerencia, y no define ni pone.
	e.sql(t, `UPDATE projects SET visibility = 'private' WHERE slug = 'jig'`)
	e.addUser(t, "leo", "reader", false)
	e.cookie = e.loginAs(t, "leo")
	if b := body(e.get(t, projects)); strings.Contains(b, "pagos") {
		t.Error("sale el valor de un proyecto que no puede leer")
	}
	if w := e.get(t, defs); w.Code != http.StatusNotFound {
		t.Errorf("la definición se abre sin ser dueño: %d", w.Code)
	}
	e.cpost(t, defs, url.Values{"nombre": {"colada"}, "clase": {"text"}})
	e.cpost(t, defs+"/"+id+"/borrar", url.Values{})
	e.cpost(t, settings, url.Values{"prop-" + id: {"mio"}})
	if n := e.cuenta(t, `SELECT count(*) FROM org_properties WHERE name = 'equipo'`); n != 1 {
		t.Error("borró una propiedad sin ser dueño")
	}
	if n := e.cuenta(t, `SELECT count(*) FROM org_properties WHERE name = 'colada'`); n != 0 {
		t.Error("creó una propiedad sin ser dueño")
	}
	if n := e.cuenta(t, `SELECT count(*) FROM project_property_values WHERE value = 'mio'`); n != 0 {
		t.Error("cambió un valor sin administrar el proyecto")
	}

	// Un colaborador externo que administra el proyecto: ni ve ni cambia.
	e.sql(t, `UPDATE projects SET visibility = 'public' WHERE slug = 'jig'`)
	nina := e.addUser(t, "nina", "", false)
	e.sql(t, `INSERT INTO project_roles (org_id, project_id, user_id, role) SELECT org_id, id, $1, 'maintainer' FROM projects WHERE slug = 'jig'`, nina.ID)
	e.cookie = e.loginAs(t, "nina")
	if w := e.get(t, settings); w.Code != http.StatusNotFound || strings.Contains(body(w), "pagos") {
		t.Errorf("ve las propiedades sin ser de la organización: %d", w.Code)
	}
	if b := body(e.get(t, "/equipo/jig/ajustes")); strings.Contains(b, "ajustes/propiedades") {
		t.Error("los ajustes ofrecen la pestaña a quien no es de la organización")
	}
	e.cpost(t, settings, url.Values{"prop-" + id: {"mio"}})
	if n := e.cuenta(t, `SELECT count(*) FROM project_property_values WHERE value = 'mio'`); n != 0 {
		t.Error("cambió un valor sin ser de la organización")
	}
	for _, path := range []string{projects, "/equipo/jig", defs} {
		if strings.Contains(body(e.get(t, path)), "pagos") {
			t.Errorf("%s enseña el valor a quien no es de la organización", path)
		}
		if strings.Contains(body(e.anon(t, path)), "pagos") {
			t.Errorf("%s sin sesión enseña el valor", path)
		}
	}
}
