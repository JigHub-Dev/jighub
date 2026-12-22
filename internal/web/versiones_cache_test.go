package web_test

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

// La caché de las descargas de una versión sigue a la visibilidad: nada privado ni en borrador se guarda, lo público dura
// poco, y al pasar a privado deja de salir como público.
func TestReleaseDownloadCacheFollowsVisibility(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	base := "/equipo/jig/versiones"
	read := e.newToken(t, "lectura", "project.read")
	for _, v := range []struct{ tag, accion string }{{"v1", "publicar"}, {"v2", "borrador"}} {
		expect(t, e.postForm(t, base, url.Values{"etiqueta": {v.tag}, "cambio": {"2"}, "accion": {v.accion}}), http.StatusSeeOther)
		expect(t, e.postFiles(t, base+"/"+v.tag+"/adjuntos", map[string][]byte{"app.bin": []byte("binario")}), http.StatusSeeOther)
	}
	var generated string
	for i := 0; i < 100 && generated == ""; i++ {
		_, o := e.api(t, "/api/v1/projects/equipo/jig/releases/v1", read)
		for _, a := range o["assets"].([]any) {
			am := a.(map[string]any)
			if am["state"] == "ready" && strings.HasSuffix(am["name"].(string), ".zip") {
				generated = am["name"].(string)
			}
		}
		if generated == "" {
			time.Sleep(50 * time.Millisecond)
		}
	}
	if generated == "" {
		t.Fatal("los archivos de la versión no quedaron listos")
	}
	attached := base + "/v1/descargar/app.bin"
	published := []string{attached, attached + ".sha256", base + "/v1/descargar/" + generated, base + "/v1/descargar/" + generated + ".sha256"}
	draft := []string{base + "/v2/descargar/app.bin", base + "/v2/descargar/app.bin.sha256"}

	check := func(who *env, path string, status int, want string) {
		t.Helper()
		w := who.get(t, path)
		if got := w.Header().Get("Cache-Control"); w.Code != status || got != want {
			t.Errorf("%s: %d %q, quería %d %q", path, w.Code, got, status, want)
		}
	}
	setVisibility := func(v string) {
		t.Helper()
		if _, err := e.pl.Exec(context.Background(), `UPDATE projects SET visibility = $1 WHERE slug = 'jig'`, v); err != nil {
			t.Fatal(err)
		}
	}
	anon := &env{h: e.h}

	// Privado: con permiso se entrega sin guardar; sin él, un 404 que tampoco se guarda.
	for _, p := range published {
		check(e, p, http.StatusOK, "private, no-store")
		check(anon, p, http.StatusNotFound, "no-store")
	}
	check(e, base+"/v1/descargar/no-esta.bin", http.StatusNotFound, "no-store")

	setVisibility("public")
	for _, p := range published {
		check(anon, p, http.StatusOK, "public, max-age=300")
		if v := strings.Join(anon.get(t, p).Header().Values("Vary"), ", "); !strings.Contains(v, "Authorization, Cookie") {
			t.Errorf("%s: Vary %q", p, v)
		}
	}
	// Un borrador de un proyecto público no sale en público.
	for _, p := range draft {
		check(e, p, http.StatusOK, "private, no-store")
		check(anon, p, http.StatusNotFound, "no-store")
	}

	// Público que pasa a privado.
	setVisibility("private")
	for _, p := range published {
		check(anon, p, http.StatusNotFound, "no-store")
		check(e, p, http.StatusOK, "private, no-store")
	}
}

// Lo que no cambia (un @N) y el crudo de la punta solo se guardan en el navegador si el proyecto es público.
func TestFixedRevisionCacheFollowsVisibility(t *testing.T) {
	eachJigd(t, func(t *testing.T, e *env) {
		const largo = "private, max-age=31536000, immutable"
		for _, v := range []string{"private", "public"} {
			e.sql(t, `UPDATE projects SET visibility = '`+v+`' WHERE slug = 'jig'`)
			for path, publico := range map[string]string{
				"/equipo/jig/descargar/@2.zip":   largo,
				"/equipo/jig/crudo/@3/a.go":      largo,
				"/equipo/jig/crudo/a.go":         "private, no-cache",
				"/equipo/jig/arbol-lateral/@1":   largo,
				"/equipo/jig/cambio/2/diff.json": "private, max-age=86400",
				"/equipo/jig/diff-rango/@1..@3":  "private, max-age=86400",
			} {
				want := "private, no-store"
				if v == "public" {
					want = publico
				}
				w := e.get(t, path)
				if got := w.Header().Get("Cache-Control"); w.Code != http.StatusOK || got != want {
					t.Errorf("%s %s: %d %q, quería %q", v, path, w.Code, got, want)
				}
			}
		}
	})
}
