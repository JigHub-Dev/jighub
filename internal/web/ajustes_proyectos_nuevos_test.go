package web_test

import (
	"context"
	"net/http"
	"net/url"
	"testing"

	"jighub/internal/authz"
)

func TestAjustesDeProyectosNuevosDesdeLaWeb(t *testing.T) {
	e := newSubEnv(t) // ana, dueña de «equipo», con el proyecto «jig»
	ctx := context.Background()
	org, _ := e.q.GetOrgBySlug(ctx, "equipo")
	const page = "/orgs/equipo/proyectos-nuevos"

	expect(t, e.get(t, page), 200, "Valores por omisión", "Partir de las de fábrica")
	expect(t, e.get(t, page+"?de=fabrica"), 200, "buen primer cambio, 16a34a")
	expect(t, e.cpost(t, page, url.Values{"visibilidad": {"internal"}, "etiquetas": {"fallo, rojo"}}), http.StatusUnprocessableEntity, "línea 1", "fallo, rojo")
	if _, err := e.q.GetOrgNewProjectSettings(ctx, org.ID); err == nil {
		t.Fatal("con un error no se guarda nada")
	}
	expect(t, e.cpost(t, page, url.Values{"visibilidad": {"internal"}, "etiquetas": {"fallo, dc2626, Algo roto"}}), http.StatusSeeOther)
	set, err := e.q.GetOrgNewProjectSettings(ctx, org.ID)
	if err != nil || set.Visibility != authz.VisInternal {
		t.Fatalf("no se guardó: %+v %v", set, err)
	}
	expect(t, e.get(t, "/nuevo/visibilidad?org=equipo"), 200, `value="internal" checked`)

	// Las secciones apagadas se guardan y salen marcadas.
	expect(t, e.cpost(t, page, url.Values{"visibilidad": {"internal"}, "apagada": {"wiki", "discusiones"}}), http.StatusSeeOther)
	if set, err = e.q.GetOrgNewProjectSettings(ctx, org.ID); err != nil || set.IssuesOff || !set.WikiOff || !set.DiscussionsOff {
		t.Fatalf("secciones: %+v %v", set, err)
	}
	expect(t, e.get(t, page), 200, "Secciones apagadas", `value="wiki" checked`, `value="discusiones" checked`)
	expect(t, e.cpost(t, page, url.Values{"apagada": {"codigo"}}), http.StatusUnprocessableEntity, "No existe la sección")

	// Quien no administra la organización ni la ve ni la cambia.
	owner := e.cookie
	e.addUser(t, "beto", "maintainer", false)
	e.cookie = e.loginAs(t, "beto")
	expect(t, e.get(t, page), http.StatusNotFound)
	expect(t, e.cpost(t, page, url.Values{"visibilidad": {"public"}}), http.StatusNotFound)
	e.cookie = owner
	if set, err = e.q.GetOrgNewProjectSettings(ctx, org.ID); err != nil || set.Visibility != authz.VisInternal {
		t.Fatalf("lo cambió quien no podía: %+v %v", set, err)
	}
}
