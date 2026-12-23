package web_test

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// La dueña crea un rol, lo pone en un proyecto y se ve; quien no es dueño no define ni pone, y de fuera de la organización la
// pantalla no existe (docs/diseno/roles-propios.md).
func TestRolPropioEnLaWeb(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	e.get(t, "/equipo/jig/tronco")
	const defs, access = "/orgs/equipo/roles", "/equipo/jig/ajustes/acceso"

	if w := e.cpost(t, defs, url.Values{"nombre": {"Revisor <i>"}, "base": {"reader"}, "permiso": {"project.approve"}}); w.Code != http.StatusSeeOther {
		t.Fatalf("crear: %d", w.Code)
	}
	var id string
	if err := e.pl.QueryRow(context.Background(), `SELECT id::text FROM org_custom_roles`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	if b := body(e.get(t, defs)); !strings.Contains(b, "Revisor &lt;i&gt;") || strings.Contains(b, "Revisor <i>") || !strings.Contains(b, "Crear un rol") {
		t.Error("la pestaña enseña el rol, escapado, y el formulario")
	}
	// Un permiso de dueño mandado a mano no entra.
	e.cpost(t, defs, url.Values{"nombre": {"Todo"}, "base": {"reader"}, "permiso": {"project.delete"}})
	if n := e.cuenta(t, `SELECT count(*) FROM org_custom_roles`); n != 1 {
		t.Error("admitió un permiso de dueño")
	}

	e.addUser(t, "leo", "reader", false)
	if w := e.cpost(t, access+"/rol-propio", url.Values{"usuario": {"leo"}, "rol_propio": {id}}); w.Code != http.StatusSeeOther {
		t.Fatalf("poner: %d", w.Code)
	}
	if n := e.cuenta(t, `SELECT count(*) FROM project_roles WHERE custom_role_id IS NOT NULL AND role = 'reader'`); n != 1 {
		t.Fatalf("no se puso: %d", n)
	}
	if b := body(e.get(t, access)); !strings.Contains(b, "Poner un rol propio") || !strings.Contains(b, "Revisor &lt;i&gt;") {
		t.Error("la pantalla de acceso no lo enseña")
	}

	admin := e.cookie
	e.cookie = e.loginAs(t, "leo")
	if b := body(e.get(t, defs)); !strings.Contains(b, "Revisor &lt;i&gt;") || strings.Contains(b, "Crear un rol") {
		t.Error("un miembro ve la lista sin formularios")
	}
	e.cpost(t, defs, url.Values{"nombre": {"colado"}, "base": {"reader"}, "permiso": {"project.land"}})
	e.cpost(t, defs+"/"+id+"/editar", url.Values{"nombre": {"Revisor"}, "permiso": {"project.land"}})
	e.cpost(t, defs+"/"+id+"/borrar", url.Values{})
	e.cpost(t, access+"/rol-propio", url.Values{"usuario": {"leo"}, "rol_propio": {id}})
	if n := e.cuenta(t, `SELECT count(*) FROM org_custom_roles WHERE permissions = ARRAY['project.approve']`); n != 1 {
		t.Error("un lector tocó los roles")
	}
	if n := e.cuenta(t, `SELECT count(*) FROM org_custom_roles`); n != 1 {
		t.Error("un lector creó un rol")
	}

	// Quien ya no es de la organización no sabe que existen.
	e.sql(t, `DELETE FROM org_members WHERE user_id = (SELECT id FROM users WHERE handle = 'leo')`)
	if w := e.get(t, defs); w.Code != http.StatusNotFound {
		t.Errorf("de fuera se abre: %d", w.Code)
	}

	e.cookie = admin
	if w := e.cpost(t, defs+"/"+id+"/borrar", url.Values{}); w.Code != http.StatusSeeOther {
		t.Fatalf("borrar: %d", w.Code)
	}
	if n := e.cuenta(t, `SELECT count(*) FROM project_roles WHERE custom_role_id IS NOT NULL`); n != 0 {
		t.Error("quedó puesto un rol borrado")
	}
}
