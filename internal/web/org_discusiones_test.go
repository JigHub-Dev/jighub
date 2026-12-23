package web_test

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"jighub/internal/store"
)

// Discusiones de la organización (docs/COMUNIDAD-WEB.md): salen de un proyecto suyo y nadie ve por la organización lo que
// no ve en el proyecto.

const (
	orgDiscGo     = "/orgs/equipo/discusiones"
	orgDiscChoose = "/orgs/equipo/presentacion/discusiones"
	orgDiscRows   = "SELECT count(*) FROM org_discussions"
)

func TestDiscusionesDeLaOrganizacionPermisosYVisibilidad(t *testing.T) {
	e, beto, p := discEnv(t) // «jig» público, ana dueña, beto de fuera
	ctx := context.Background()
	anon := &env{h: e.h, q: e.q}
	sinNada := func(who *env, label string) {
		t.Helper()
		expect(t, who.get(t, orgDiscGo), http.StatusNotFound)
		b := expect(t, who.get(t, "/equipo"), http.StatusOK)
		if strings.Contains(b, orgDiscGo) || strings.Contains(b, "Version estrenada") || strings.Contains(b, "Charla fijada") {
			t.Errorf("%s: la página de la organización enseña discusiones que no debe", label)
		}
	}
	for _, d := range []url.Values{
		{"categoria": {"anuncios"}, "titulo": {"Version estrenada"}, "texto": {"texto"}},
		{"categoria": {"general"}, "titulo": {"Charla fijada"}, "texto": {"texto"}},
		{"categoria": {"general"}, "titulo": {"Charla suelta"}, "texto": {"texto"}},
		{"categoria": {"anuncios"}, "titulo": {"Anuncio retirado"}, "texto": {"texto"}},
	} {
		expect(t, e.cpost(t, "/equipo/jig/discusiones", d), 303)
	}
	expect(t, e.cpost(t, "/equipo/jig/discusiones/2/estado", url.Values{"accion": {"fijar"}}), 303)
	expect(t, e.cpost(t, "/equipo/jig/discusiones/4/estado", url.Values{"accion": {"ocultar"}}), 303)

	sinNada(anon, "sin elegir proyecto")

	// Solo dueños.
	choose := url.Values{"proyecto": {p.ID.String()}}
	beto.cpost(t, orgDiscChoose, choose)
	carla := e.addUser(t, "carla", "maintainer", false)
	other := &env{h: e.h, q: e.q, srv: e.srv, service: e.service, pl: e.pl}
	other.sessionFor(t, carla.ID)
	other.cpost(t, orgDiscChoose, choose)
	if n := countRows(t, e, orgDiscRows); n != 0 {
		t.Fatalf("alguien que no es dueño eligió el proyecto (%d)", n)
	}

	// Un proyecto de otra organización no vale.
	otra, err := e.q.CreateOrg(ctx, store.CreateOrgParams{Slug: "otra", Name: "Otra"})
	if err != nil {
		t.Fatal(err)
	}
	ajeno, err := e.q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: otra.ID, Slug: "ajeno", Name: "ajeno", JigdProject: "ajeno", Visibility: "public"})
	if err != nil {
		t.Fatal(err)
	}
	e.cpost(t, orgDiscChoose, url.Values{"proyecto": {ajeno.ID.String()}})
	if n := countRows(t, e, orgDiscRows); n != 0 {
		t.Fatalf("se eligió un proyecto de otra organización (%d)", n)
	}

	expect(t, e.cpost(t, orgDiscChoose, choose), 303)
	expect(t, e.get(t, "/orgs/equipo/presentacion"), http.StatusOK, `value="`+p.ID.String()+`" selected`)
	if n := countRows(t, e, "SELECT count(*) FROM audit_events WHERE action = 'org.discussions.changed'"); n != 1 {
		t.Errorf("auditoría: %d", n)
	}
	b := expect(t, anon.get(t, "/equipo"), http.StatusOK, `href="`+orgDiscGo+`"`, "Version estrenada", "Charla fijada")
	if strings.Contains(b, "Charla suelta") || strings.Contains(b, "Anuncio retirado") {
		t.Error("solo salen las fijadas y los anuncios, sin lo oculto")
	}
	w := anon.get(t, orgDiscGo)
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/equipo/jig/discusiones" {
		t.Fatalf("la dirección de la organización: %d %q", w.Code, w.Header().Get("Location"))
	}

	// Privado: solo quien lo puede leer.
	e.sql(t, `UPDATE projects SET visibility = 'private' WHERE id = $1`, p.ID)
	sinNada(anon, "proyecto privado, sin sesión")
	sinNada(beto, "proyecto privado, sin acceso")
	expect(t, e.get(t, "/equipo"), http.StatusOK, "Version estrenada")
	expect(t, e.get(t, orgDiscGo), http.StatusSeeOther)

	// Apagadas: nadie, tampoco quien lo mantiene.
	e.sql(t, `UPDATE projects SET visibility = 'public', discussions_on = false WHERE id = $1`, p.ID)
	sinNada(e, "discusiones apagadas")

	// Archivado: la elección se borra y no vuelve al desarchivar.
	e.sql(t, `UPDATE projects SET discussions_on = true, archived_at = now() WHERE id = $1`, p.ID)
	if n := countRows(t, e, orgDiscRows); n != 0 {
		t.Errorf("archivado, la elección sigue (%d)", n)
	}
	e.sql(t, `UPDATE projects SET archived_at = NULL WHERE id = $1`, p.ID)
	sinNada(anon, "tras desarchivar")

	// Traspasado a otra organización: ninguna de las dos queda apuntando a él.
	expect(t, e.cpost(t, orgDiscChoose, choose), 303)
	e.sql(t, `UPDATE projects SET org_id = $2 WHERE id = $1`, p.ID, otra.ID)
	if n := countRows(t, e, orgDiscRows); n != 0 {
		t.Errorf("traspasado, la elección sigue (%d)", n)
	}
	expect(t, anon.get(t, orgDiscGo), http.StatusNotFound)
}

// La lista de todos los proyectos de la organización solo trae los que quien mira puede leer, también en la cuenta.
func TestDiscusionesDeTodosLosProyectosDeLaOrganizacion(t *testing.T) {
	e, beto, p := discEnv(t)
	anon := &env{h: e.h, q: e.q}
	const todas = "/orgs/equipo/todas-las-discusiones"
	for _, d := range []url.Values{
		{"categoria": {"anuncios"}, "titulo": {"Version estrenada"}, "texto": {"texto"}},
		{"categoria": {"preguntas"}, "titulo": {"Como se instala"}, "texto": {"texto"}},
	} {
		expect(t, e.cpost(t, "/equipo/jig/discusiones", d), 303)
	}
	expect(t, anon.get(t, "/equipo"), http.StatusOK, `href="`+todas+`"`)
	expect(t, anon.get(t, todas), http.StatusOK, "Version estrenada", "Como se instala", "2 discusiones.")
	b := expect(t, anon.get(t, todas+"?ver=anuncios"), http.StatusOK, "Version estrenada")
	if strings.Contains(b, "Como se instala") {
		t.Error("en Anuncios sale una pregunta")
	}
	b = expect(t, beto.get(t, todas+"?ver=sin-responder"), http.StatusOK, "Como se instala")
	if strings.Contains(b, "Version estrenada") {
		t.Error("en Sin responder sale un anuncio")
	}

	e.sql(t, `UPDATE projects SET visibility = 'private' WHERE id = $1`, p.ID)
	b = beto.get(t, todas).Body.String()
	if strings.Contains(b, "Version estrenada") || strings.Contains(b, "Como se instala") || strings.Contains(b, "2 discusiones") {
		t.Error("quien no lee el proyecto ve sus discusiones o su cuenta")
	}
	expect(t, e.get(t, todas), http.StatusOK, "Version estrenada")
	expect(t, anon.get(t, "/orgs/nadie/todas-las-discusiones"), http.StatusNotFound)
}
