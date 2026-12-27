package web_test

import (
	"bytes"
	"context"
	"image/png"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"jighub/internal/store"
)

func TestImagenDelProyectoEnCabeceraYTarjeta(t *testing.T) {
	e, jig, _ := seoEnv(t)
	e.login(t)
	anon := &env{h: e.h, q: e.q}
	const card, src, up = "/equipo/jig/tarjeta.png", "/equipo/jig/portada", "/equipo/jig/ajustes/portada"

	setVis(t, e, jig, "public")
	generated := anon.get(t, card)
	isPNG(t, generated)
	if strings.Contains(body(e.get(t, "/equipo/jig/")), `class="cod-imagen"`) {
		t.Error("sin imagen subida la cabecera sale como siempre")
	}

	expect(t, e.postCover(t, up, origin, photo(t)), http.StatusSeeOther)
	expect(t, e.get(t, "/equipo/jig/"), 200, `class="cod-imagen"`, `src="/equipo/jig/portada?v=`)

	own := anon.get(t, card)
	isPNG(t, own)
	etag := own.Header().Get("ETag")
	if !strings.HasPrefix(etag, `"imagen-`) || own.Header().Get("Cache-Control") != "public, no-cache" {
		t.Errorf("cabeceras: etag=%q cc=%q", etag, own.Header().Get("Cache-Control"))
	}
	if bytes.Contains(own.Body.Bytes(), []byte("GPS-SECRETO")) {
		t.Error("los metadatos siguen en la tarjeta")
	}
	img, err := png.Decode(bytes.NewReader(own.Body.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	// photo es de 16 a 9 y negra: entra entera, y lo que sobra a los lados toma el color de su borde.
	if r, _, _, _ := img.At(600, 315).RGBA(); r > 0x2000 {
		t.Errorf("el centro no es la imagen subida: %x", r)
	}
	if r, _, _, _ := img.At(5, 315).RGBA(); r > 0x2000 {
		t.Errorf("el lado no toma el color del borde de la imagen: %x", r)
	}
	q := httptest.NewRequest(http.MethodGet, "http://localhost:8080"+card, nil)
	q.Header.Set("If-None-Match", etag)
	again := httptest.NewRecorder()
	e.h.ServeHTTP(again, q)
	if again.Code != http.StatusNotModified || again.Body.Len() != 0 {
		t.Errorf("If-None-Match: %d con %d bytes", again.Code, again.Body.Len())
	}

	// Privado: la imagen ni sin cuenta ni con una cuenta que no ve el proyecto, y la tarjeta no existe para nadie.
	setVis(t, e, jig, "private")
	for _, p := range []string{card, src} {
		if w := anon.get(t, p); w.Code != http.StatusNotFound {
			t.Errorf("privado sin sesión %s: %d", p, w.Code)
		}
	}
	if w := e.get(t, card); w.Code != http.StatusNotFound {
		t.Errorf("la tarjeta de un privado es un 404 también con sesión: %d", w.Code)
	}
	seen := e.get(t, src)
	expect(t, seen, 200)
	if cc := seen.Header().Get("Cache-Control"); cc != "no-store" {
		t.Errorf("lo privado no se guarda en ninguna caché: %q", cc)
	}
	owner := e.cookie
	e.sessionFor(t, e.addUser(t, "carla", "", false).ID)
	expect(t, e.get(t, src), http.StatusNotFound)
	// Ni en una revalidación con la etiqueta en la mano.
	q = httptest.NewRequest(http.MethodGet, "http://localhost:8080"+src, nil)
	q.AddCookie(e.cookie)
	q.Header.Set("If-None-Match", seen.Header().Get("ETag"))
	again = httptest.NewRecorder()
	e.h.ServeHTTP(again, q)
	if again.Code != http.StatusNotFound {
		t.Errorf("con ETag y sin permiso: %d", again.Code)
	}

	// Interno: tampoco sale sin cuenta.
	setVis(t, e, jig, "internal")
	for _, p := range []string{card, src} {
		if w := anon.get(t, p); w.Code != http.StatusNotFound {
			t.Errorf("interno sin sesión %s: %d", p, w.Code)
		}
	}

	// Quitarla la borra y vuelve la generada.
	e.cookie = owner
	setVis(t, e, jig, "public")
	expect(t, e.cpost(t, up+"/quitar", url.Values{}), http.StatusSeeOther)
	back := anon.get(t, card)
	isPNG(t, back)
	if strings.HasPrefix(back.Header().Get("ETag"), `"imagen-`) {
		t.Error("tras quitarla sigue saliendo la imagen subida")
	}
	var n int
	if err := e.pool(t).QueryRow(context.Background(), `SELECT count(*) FROM project_covers`).Scan(&n); err != nil || n != 0 {
		t.Errorf("quedaron %d imágenes (%v)", n, err)
	}
}

// Solo la sube o la quita quien administra, y lo que no es una imagen de mapa de bits no entra.
func TestImagenDelProyectoPermisosYArchivosHostiles(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	const page, up = "/equipo/jig/ajustes/presentacion", "/equipo/jig/ajustes/portada"
	count := func() (n int) {
		t.Helper()
		if err := e.pool(t).QueryRow(context.Background(), `SELECT count(*) FROM project_covers`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	for name, data := range map[string][]byte{
		"SVG":                []byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`),
		"HTML":               []byte("<!doctype html><script>alert(1)</script>"),
		"demasiados píxeles": []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\x0dIHDR\x00\x00\x4e\x20\x00\x00\x4e\x20\x08\x02\x00\x00\x00\x00\x00\x00\x00"),
		"cortada":            []byte("\x89PNG\r\n\x1a\nbasura"),
	} {
		expect(t, e.postCover(t, up, origin, data), http.StatusSeeOther)
		if count() != 0 {
			t.Fatalf("%s: se guardó", name)
		}
	}
	expect(t, e.postCover(t, up, origin, photo(t)), http.StatusSeeOther)
	var actions int
	if err := e.pool(t).QueryRow(context.Background(), `SELECT count(*) FROM audit_events WHERE action = 'project.cover.set'`).Scan(&actions); err != nil || actions != 1 {
		t.Errorf("auditoría: %d %v", actions, err)
	}

	org, err := e.q.GetOrgBySlug(context.Background(), "equipo")
	if err != nil {
		t.Fatal(err)
	}
	for _, role := range []string{"", "reader", "contributor"} {
		u := e.addUser(t, "sin-"+role+"x", "", false)
		if role != "" {
			if err := e.q.AddOrgMember(context.Background(), store.AddOrgMemberParams{OrgID: org.ID, UserID: u.ID, Role: role}); err != nil {
				t.Fatal(err)
			}
		}
		e.sessionFor(t, u.ID)
		for _, w := range []*httptest.ResponseRecorder{e.postCover(t, up, origin, photo(t)), e.cpost(t, up+"/quitar", url.Values{})} {
			if w.Code == http.StatusSeeOther && w.Header().Get("Location") == page {
				t.Errorf("rol %q: pudo cambiar la imagen", role)
			}
		}
		if count() != 1 {
			t.Fatalf("rol %q: la imagen debía seguir", role)
		}
	}
}
