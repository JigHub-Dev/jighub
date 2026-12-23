package web_test

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

func TestReleaseLatestDownload(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	base := "/equipo/jig/versiones"
	last := base + "/ultima/descargar/"
	read := e.newToken(t, "lectura", "project.read")
	other := e.newToken(t, "otro", "org.read")
	anon := &env{h: e.h}

	publish := func(tag, tx string, extra url.Values) {
		t.Helper()
		form := url.Values{"etiqueta": {tag}, "cambio": {tx}, "accion": {"publicar"}}
		for k, v := range extra {
			form[k] = v
		}
		expect(t, e.postForm(t, base, form), http.StatusSeeOther)
	}
	goes := func(who *env, name, want string) {
		t.Helper()
		w := who.get(t, last+name)
		if w.Code != http.StatusFound || w.Header().Get("Location") != base+want || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("%s: %d %q %q", name, w.Code, w.Header().Get("Location"), w.Header().Get("Cache-Control"))
		}
	}

	// Sin versiones, o solo con un borrador, no hay última.
	expect(t, e.get(t, last+"codigo.zip"), http.StatusNotFound)
	expect(t, e.postForm(t, base, url.Values{"etiqueta": {"v0.0"}, "cambio": {"1"}, "accion": {"borrador"}}), http.StatusSeeOther)
	expect(t, e.get(t, last+"codigo.zip"), http.StatusNotFound)

	publish("v0.1", "2", nil)
	publish("v0.2-rc1", "3", url.Values{"preliminar": {"1"}}) // una preliminar no es «la última»
	expect(t, e.postFiles(t, base+"/v0.1/adjuntos", map[string][]byte{"herramienta.bin": []byte("binario")}), http.StatusSeeOther)

	goes(e, "codigo.tar.gz", "/v0.1/descargar/jig-v0.1.tar.gz")
	goes(e, "codigo.zip.sha256", "/v0.1/descargar/jig-v0.1.zip.sha256")
	goes(e, "jig-v0.1.zip", "/v0.1/descargar/jig-v0.1.zip")
	goes(e, "Herramienta.BIN", "/v0.1/descargar/herramienta.bin")
	goes(e, "herramienta.bin.sha256", "/v0.1/descargar/herramienta.bin.sha256")
	goes(e, "SHA256SUMS", "/v0.1/descargar/SHA256SUMS")
	expect(t, e.get(t, base+"/v0.1/descargar/SHA256SUMS"), 200, "  herramienta.bin")

	// Lo que la última no tiene es 404, también lo de otra versión y lo que intenta salirse.
	for _, name := range []string{"nada.zip", "jig-v0.2-rc1.zip", "codigo.rar", "..%2F..%2Fv0.2-rc1", "%2F%2Fejemplo.test", ".sha256"} {
		w := e.get(t, last+name)
		if w.Code < 400 || w.Header().Get("Location") != "" {
			t.Fatalf("%s: %d %q", name, w.Code, w.Header().Get("Location"))
		}
	}

	// La página de la última enseña la dirección fija; la de otra, no.
	expect(t, e.get(t, base+"/v0.1"), 200, "/equipo/jig/versiones/ultima/descargar/codigo.tar.gz",
		"/v0.1/descargar/SHA256SUMS", "subido por ") // las sumas enlazadas y quién subió el adjunto
	if b := body(e.get(t, base+"/v0.2-rc1")); strings.Contains(b, "versiones/ultima/descargar/") {
		t.Fatal("una preliminar enseña la dirección de la última")
	}

	// Un adjunto llamado como el alias gana al código generado.
	expect(t, e.postFiles(t, base+"/v0.1/adjuntos", map[string][]byte{"codigo.zip": []byte("el suyo")}), http.StatusSeeOther)
	goes(e, "codigo.zip", "/v0.1/descargar/codigo.zip")

	// Privado: como la descarga de una versión.
	if w := anon.get(t, last+"codigo.tar.gz"); w.Code != http.StatusNotFound || w.Header().Get("Location") != "" {
		t.Fatalf("sin cuenta en privado: %d", w.Code)
	}
	if w := e.bearerGet(t, last+"codigo.tar.gz", read); w.Code != http.StatusFound {
		t.Fatalf("con token: %d", w.Code)
	}
	if w := e.bearerGet(t, last+"codigo.tar.gz", other); w.Code != http.StatusNotFound {
		t.Fatalf("token sin project.read: %d", w.Code)
	}
	if w := e.bearerGet(t, last+"codigo.tar.gz", "jh_pat_"+strings.Repeat("y", 40)); w.Code != http.StatusUnauthorized {
		t.Fatalf("token malo: %d", w.Code)
	}

	// Público: sin cuenta.
	if _, err := e.pl.Exec(context.Background(), `UPDATE projects SET visibility = 'public' WHERE slug = 'jig'`); err != nil {
		t.Fatal(err)
	}
	goes(anon, "codigo.tar.gz", "/v0.1/descargar/jig-v0.1.tar.gz")
}
