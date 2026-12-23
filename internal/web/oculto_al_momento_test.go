package web_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"jighub/internal/community"
	"jighub/internal/store"
)

// Lo que deja de verse no sale en la petición siguiente, tampoco como un 304 a quien guardó la respuesta anterior.

// anonIfNone pide sin sesión, con la etiqueta de la respuesta que ya se tenía.
func (e *env) anonIfNone(t *testing.T, path, etag string) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(http.MethodGet, "http://localhost:8080"+path, nil)
	r.Header.Set("If-None-Match", etag)
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, r)
	return w
}

// conTemaYVersion deja equipo/jig público, listado, con el tema «cosecha» y una versión publicada.
func conTemaYVersion(t *testing.T, e *env) store.Project {
	t.Helper()
	ctx := context.Background()
	e.login(t)
	jig := publicJig(t, e)
	if err := e.q.SetProjectPresentation(ctx, store.SetProjectPresentationParams{ID: jig.ID, Topics: []string{"cosecha"}, Listed: true, DiscussionsOn: true}); err != nil {
		t.Fatal(err)
	}
	e.sql(t, `INSERT INTO releases (project_id, tag, tx, title, state, created_by, created_by_id, published_at)
		VALUES ($1, 'v1.0', 1, 'Primera', 'published', 'ana', $2, now())`, jig.ID, mustUser(t, e, "ana").ID)
	return jig
}

// etiquetaCon pide path sin sesión, comprueba que enseña want y da su etiqueta.
func etiquetaCon(t *testing.T, e *env, path, want string) string {
	t.Helper()
	w := e.anon(t, path)
	etag := w.Header().Get("ETag")
	expect(t, w, http.StatusOK, want)
	if etag == "" || !strings.Contains(w.Header().Get("Cache-Control"), "no-cache") {
		t.Fatalf("%s: se puede reusar sin preguntar: %v", path, w.Header())
	}
	return etag
}

func TestProyectoQuePasaAPrivadoNoSaleNiUnMomentoMas(t *testing.T) {
	e := newEnv(t)
	jig := conTemaYVersion(t, e)
	org := etiquetaCon(t, e, "/orgs/equipo/versiones.atom", "equipo/jig v1.0")
	tema := etiquetaCon(t, e, "/temas.atom?tema=cosecha", "equipo/jig")
	expect(t, e.anon(t, "/temas"), http.StatusOK, "cosecha")

	e.sql(t, `UPDATE projects SET visibility = 'private' WHERE id = $1`, jig.ID)

	for path, etag := range map[string]string{"/orgs/equipo/versiones.atom": org, "/temas.atom?tema=cosecha": tema} {
		if b := expect(t, e.anonIfNone(t, path, etag), http.StatusOK, "<feed"); strings.Contains(b, "equipo/jig") {
			t.Errorf("%s: sigue saliendo: %s", path, b)
		}
	}
	if strings.Contains(body(e.anon(t, "/temas")), "cosecha") {
		t.Error("/temas sigue enseñando el tema de un proyecto privado")
	}
}

func TestOrganizacionQueSeCierraNoSaleNiUnMomentoMas(t *testing.T) {
	e := newEnv(t)
	jig := conTemaYVersion(t, e)
	org := etiquetaCon(t, e, "/orgs/equipo/versiones.atom", "equipo/jig v1.0")

	// Cerrar una organización es dejarla sin nada público y declararla privada.
	e.sql(t, `UPDATE projects SET visibility = 'private' WHERE id = $1`, jig.ID)
	e.sql(t, `UPDATE organizations SET private = true WHERE slug = 'equipo'`)

	expect(t, e.anonIfNone(t, "/orgs/equipo/versiones.atom", org), http.StatusNotFound)
}

func TestPersonaQueSeOcultaNoSaleNiUnMomentoMas(t *testing.T) {
	e := newEnv(t)
	conTemaYVersion(t, e)
	perfil := etiquetaCon(t, e, "/u/ana.atom", "Versión v1.0 de equipo/jig")

	e.sql(t, `UPDATE users SET profile_hidden = true WHERE handle = 'ana'`)

	expect(t, e.anonIfNone(t, "/u/ana.atom", perfil), http.StatusNotFound)
}

// Ocultar algo que no es lo más nuevo no mueve ninguna fecha, pero sí la etiqueta del feed.
func TestDiscusionOcultaNoSaleAunqueNoSeaLaUltima(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	jig := conTemaYVersion(t, e)
	jig, err := e.q.GetProject(ctx, store.GetProjectParams{OrgID: jig.OrgID, Slug: "jig"})
	if err != nil {
		t.Fatal(err)
	}
	svc := community.New(e.pl, e.q)
	open := func(title string) store.Discussion {
		d, err := svc.OpenDiscussion(ctx, community.NewDiscussion{Project: jig, Author: mustUser(t, e, "ana"), Category: "general", Title: title, IsMaintainer: true})
		if err != nil {
			t.Fatalf("abrir %q: %v", title, err)
		}
		return d
	}
	vieja := open("La que se oculta")
	open("La que se queda")
	feed := etiquetaCon(t, e, "/equipo/jig/discusiones.atom", "La que se oculta")

	e.sql(t, `UPDATE discussions SET hidden = true WHERE id = $1`, vieja.ID)

	if b := expect(t, e.anonIfNone(t, "/equipo/jig/discusiones.atom", feed), http.StatusOK, "La que se queda"); strings.Contains(b, "La que se oculta") {
		t.Errorf("sigue saliendo: %s", b)
	}
}

func TestInsigniasYTarjetasNoGuardanLoQueDejaDeVerse(t *testing.T) {
	e := newEnv(t)
	jig := conTemaYVersion(t, e)
	e.get(t, "/equipo/jig/etiquetas") // crea las del juego por defecto
	var label string
	if err := e.pool(t).QueryRow(context.Background(), `SELECT id::text FROM labels WHERE name = 'buen primer cambio' AND project_id IS NULL LIMIT 1`).Scan(&label); err != nil {
		t.Fatal(err)
	}
	if w := e.post(t, "/equipo/jig/issues", url.Values{"titulo": {"Corregir una tilde"}, "body": {"Detalle."}, "etiqueta": {label}}, nil); w.Code != http.StatusSeeOther {
		t.Fatalf("abrir issue: %d", w.Code)
	}
	const tareas, version = "/equipo/jig/insignia/tareas.svg", "/equipo/jig/insignia/version.svg"
	const proyecto, organizacion, perfil = "/equipo/jig/tarjeta.png", "/equipo/tarjeta.png", "/u/ana/tarjeta.png"
	cuenta := etiquetaCon(t, e, tareas, "1 tarea")

	// Tarea oculta por moderación: el recuento la suelta en la petición siguiente.
	e.sql(t, `INSERT INTO conv_moderation (project_id, subject_kind, subject_key, kind, comment_id, by_name)
		SELECT project_id, subject_kind, subject_key, 'hidden', id, 'ana' FROM conv_comments WHERE project_id = $1 AND subject_kind = 'issue' AND role = 'description'`, jig.ID)
	expect(t, e.anonIfNone(t, tareas, cuenta), http.StatusOK, "ninguna ahora")

	etags := map[string]string{version: etiquetaCon(t, e, version, "v1.0")}
	for _, path := range []string{proyecto, organizacion, perfil} {
		etags[path] = etiquetaCon(t, e, path, "PNG")
	}

	// Persona que se oculta.
	e.sql(t, `UPDATE users SET profile_hidden = true WHERE handle = 'ana'`)
	expect(t, e.anonIfNone(t, perfil, etags[perfil]), http.StatusNotFound)

	// Proyecto que pasa a privado: sus insignias y su tarjeta se van, y la de la organización deja de contarlo.
	e.sql(t, `UPDATE projects SET visibility = 'private' WHERE id = $1`, jig.ID)
	for _, path := range []string{version, proyecto} {
		expect(t, e.anonIfNone(t, path, etags[path]), http.StatusNotFound)
	}
	if w := e.anonIfNone(t, organizacion, etags[organizacion]); w.Code != http.StatusOK || w.Header().Get("ETag") == etags[organizacion] {
		t.Errorf("la tarjeta de la organización sigue contando un proyecto privado: %d", w.Code)
	}

	// Organización que se cierra.
	cerrada := e.anon(t, organizacion).Header().Get("ETag")
	e.sql(t, `UPDATE organizations SET private = true WHERE slug = 'equipo'`)
	expect(t, e.anonIfNone(t, organizacion, cerrada), http.StatusNotFound)
}

// Un proyecto apartado por moderación no tiene tarjeta, ni con la copia de antes.
func TestTarjetaDeProyectoEnCuarentena(t *testing.T) {
	e := newEnv(t)
	jig := conTemaYVersion(t, e)
	const card = "/equipo/jig/tarjeta.png"
	etag := etiquetaCon(t, e, card, "PNG")
	e.sql(t, `UPDATE projects SET quarantined_at = now() WHERE id = $1`, jig.ID)
	expect(t, e.anonIfNone(t, card, etag), http.StatusNotFound)
}
