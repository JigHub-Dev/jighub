package web_test

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// La visibilidad se elige al crear la organización (privada si no se dice otra cosa) y es lo único que la decide: una pública sin
// proyectos se ve; de una privada no cuelga nada público.
func TestVisibilidadAlCrearOrganizacion(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.login(t)
	if _, err := e.pool(t).Exec(ctx, `UPDATE users SET is_instance_admin = true WHERE handle = 'ana'`); err != nil {
		t.Fatal(err)
	}
	expect(t, e.get(t, "/orgs"), 200, `name="visibilidad" value="privada" checked`, `name="visibilidad" value="publica"`)
	private := func(slug string) bool {
		t.Helper()
		org, err := e.q.GetOrgBySlug(ctx, slug)
		if err != nil {
			t.Fatal(err)
		}
		return org.Private
	}
	expect(t, e.cpost(t, "/orgs", url.Values{"slug": {"qx-cerrada"}}), 303)
	expect(t, e.cpost(t, "/orgs", url.Values{"slug": {"qx-abierta"}, "visibilidad": {"publica"}}), 303)
	if !private("qx-cerrada") || private("qx-abierta") {
		t.Fatalf("cerrada privada=%v, abierta privada=%v", private("qx-cerrada"), private("qx-abierta"))
	}

	anon := &env{h: e.h, q: e.q}
	expect(t, anon.get(t, "/qx-abierta"), http.StatusOK, "Todavía no hay proyectos públicos")
	expect(t, anon.get(t, "/qx-abierta/tarjeta.png"), http.StatusOK)
	expect(t, anon.get(t, "/qx-cerrada"), http.StatusNotFound)
	expect(t, anon.get(t, "/qx-cerrada/tarjeta.png"), http.StatusNotFound)

	// Ni tableros públicos ni patrocinio activo en la privada.
	e.cpost(t, "/qx-cerrada/tableros", url.Values{"titulo": {"A la vista"}, "visibilidad": {"public"}})
	if n := countRows(t, e, "SELECT count(*) FROM boards WHERE visibility = 'public'"); n != 0 {
		t.Errorf("la privada publicó un tablero (%d)", n)
	}
	e.cpost(t, "/orgs/qx-cerrada/patrocinio", url.Values{"activa": {"on"}, "titular": {"Apoya"}, "moneda": {"USD"}})
	if n := countRows(t, e, "SELECT count(*) FROM sponsor_profiles WHERE active"); n != 0 {
		t.Errorf("la privada activó el patrocinio (%d)", n)
	}
	// Con un tablero público, la pública no se puede hacer privada hasta resolverlo.
	expect(t, e.cpost(t, "/qx-abierta/tableros", url.Values{"titulo": {"Ruta"}, "visibilidad": {"public"}}), 303)
	expect(t, e.cpost(t, "/orgs/qx-abierta/visibilidad", url.Values{"visibilidad": {"privada"}}), 200, "No se ha cambiado nada", "Tableros públicos", "Ruta")
	if private("qx-abierta") {
		t.Error("se hizo privada con un tablero público")
	}
}

// El nombre visible tiene al crear el mismo tope que al cambiarlo.
func TestNombreDeOrganizacionAlCrearTieneTope(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.login(t)
	if _, err := e.pool(t).Exec(ctx, `UPDATE users SET is_instance_admin = true WHERE handle = 'ana'`); err != nil {
		t.Fatal(err)
	}
	expect(t, e.cpost(t, "/orgs", url.Values{"slug": {"qx-larga"}, "nombre": {strings.Repeat("y", 101)}}), 303)
	if _, err := e.q.GetOrgBySlug(ctx, "qx-larga"); err == nil {
		t.Fatal("se creó con un nombre de 101 caracteres")
	}
	expect(t, e.cpost(t, "/orgs", url.Values{"slug": {"qx-justa"}, "nombre": {"Una\r\nlínea " + strings.Repeat("y", 80)}}), 303)
	org, err := e.q.GetOrgBySlug(ctx, "qx-justa")
	if err != nil || strings.ContainsAny(org.Name, "\r\n") {
		t.Fatalf("el salto de línea queda como espacio: %q, %v", org.Name, err)
	}
}
