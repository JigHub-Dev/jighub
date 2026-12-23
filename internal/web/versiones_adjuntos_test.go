package web_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

// postFiles envía un formulario multipart del mismo origen con la sesión del entorno.
func (e *env) postFiles(t *testing.T, path string, files map[string][]byte) *httptest.ResponseRecorder {
	t.Helper()
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	for name, data := range files {
		fw, err := mw.CreateFormFile("archivo", name)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = fw.Write(data)
	}
	_ = mw.Close()
	r := httptest.NewRequest(http.MethodPost, "http://localhost:8080"+path, &body)
	r.Header.Set("Content-Type", mw.FormDataContentType())
	r.Header.Set("Origin", "http://localhost:8080")
	if e.cookie != nil {
		r.AddCookie(e.cookie)
	}
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, r)
	return w
}

func TestReleaseAttachmentsCompareAndMarkerDownload(t *testing.T) {
	e := newEnv(t)
	e.login(t)

	// Dos versiones publicadas y un marcador móvil.
	for _, v := range []struct{ tag, tx string }{{"v0.1", "1"}, {"v0.2", "3"}} {
		if w := e.postForm(t, "/equipo/jig/versiones", url.Values{"etiqueta": {v.tag}, "cambio": {v.tx}, "accion": {"publicar"}}); w.Code != http.StatusSeeOther {
			t.Fatalf("publicar %s: %d %s", v.tag, w.Code, w.Body.String()[:min(len(w.Body.String()), 300)])
		}
	}
	if w := e.postForm(t, "/equipo/jig/marcadores", url.Values{"nombre": {"produccion"}, "tipo": {"moving"}, "cambio": {"2"}, "motivo": {"a producción"}}); w.Code != http.StatusSeeOther {
		t.Fatalf("crear marcador: %d", w.Code)
	}

	// Descargar un marcador: el código del @N al que apunta ahora, con su nombre; uno móvil no es inmutable; 404 si no existe.
	var w *httptest.ResponseRecorder
	for _, format := range []string{"tar.gz", "zip"} {
		r := httptest.NewRequest(http.MethodHead, "http://localhost:8080/equipo/jig/descargar/produccion."+format, nil)
		r.AddCookie(e.cookie)
		w = httptest.NewRecorder()
		e.h.ServeHTTP(w, r)
		if w.Code != 200 || w.Header().Get("Cache-Control") != "private, no-cache" || !strings.Contains(w.Header().Get("Content-Disposition"), "jig-produccion-@2."+format) {
			t.Fatalf("%s del marcador: %d %v", format, w.Code, w.Header())
		}
	}
	if w = e.get(t, "/equipo/jig/descargar/nada.zip"); w.Code != 404 {
		t.Fatalf("un marcador que no existe: %d", w.Code)
	}
	if !strings.Contains(e.get(t, "/equipo/jig/troncos").Body.String(), "/equipo/jig/descargar/produccion.zip") {
		t.Fatal("la tabla de marcadores no enlaza la descarga")
	}

	// Comparar dos versiones.
	w = e.get(t, "/equipo/jig/versiones/comparar?de=v0.1&a=v0.2")
	b := w.Body.String()
	for _, want := range []string{"Comparar versiones", "Ver el diff completo", "/comparar/@1..@3", `value="v0.1" selected`} {
		if w.Code != 200 || !strings.Contains(b, want) {
			t.Fatalf("comparar: falta %q (código %d)", want, w.Code)
		}
	}
	if w = e.get(t, "/equipo/jig/versiones/comparar?de=v0.2&a=v0.1"); w.Code != 200 || !strings.Contains(w.Body.String(), "al revés") {
		t.Fatalf("comparar al revés: %d", w.Code)
	}
	if w = e.get(t, "/equipo/jig/versiones/comparar?de=v0.1&a=v0.1"); w.Code != http.StatusUnprocessableEntity || !strings.Contains(w.Body.String(), "mismo cambio") {
		t.Fatalf("comparar una consigo misma: %d", w.Code)
	}
	if w = e.get(t, "/equipo/jig/versiones/comparar?de=v0.1&a=nada"); w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("comparar con una que no existe: %d", w.Code)
	}
	e.postForm(t, "/equipo/jig/versiones", url.Values{"etiqueta": {"v0.3-rc1"}, "cambio": {"3"}, "accion": {"borrador"}}) // un borrador no es el valor por defecto
	if w = e.get(t, "/equipo/jig/versiones/comparar"); w.Code != 200 || !strings.Contains(w.Body.String(), `value="v0.2" selected`) {
		t.Fatalf("comparar sin elegir muestra la última contra la anterior: %d", w.Code)
	}
	if b = e.get(t, "/equipo/jig/versiones/v0.2").Body.String(); !strings.Contains(b, "/versiones/comparar?de=v0.1&amp;a=v0.2") || !strings.Contains(b, "última") {
		t.Fatal("la versión enlaza a la comparación y marca la última")
	}
	if w = e.postForm(t, "/equipo/jig/versiones", url.Values{"etiqueta": {"comparar"}, "cambio": {"3"}, "accion": {"borrador"}}); w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("«comparar» no puede ser una etiqueta: %d", w.Code)
	}

	// Adjuntos: subir (también varios), listar, bajar con su tipo y suma, contar y borrar.
	data := []byte("\x7fELF binario de prueba\n")
	if w = e.postFiles(t, "/equipo/jig/versiones/v0.2/adjuntos", map[string][]byte{"app-linux.zip": data, "app-linux.zip.asc": []byte("firma")}); w.Code != http.StatusSeeOther {
		t.Fatalf("subir: %d %s", w.Code, w.Body.String()[:min(len(w.Body.String()), 400)])
	}
	// Un archivo bastante más grande que el tope de 256 KiB de los formularios de la web sube igual, y baja entero.
	big := bytes.Repeat([]byte("0123456789abcdef"), 40<<10) // 640 KiB
	if w = e.postFiles(t, "/equipo/jig/versiones/v0.2/adjuntos", map[string][]byte{"grande.bin": big}); w.Code != http.StatusSeeOther {
		t.Fatalf("subir un archivo grande: %d %s", w.Code, w.Body.String()[:min(len(w.Body.String()), 300)])
	}
	if w = e.get(t, "/equipo/jig/versiones/v0.2/descargar/grande.bin"); w.Code != 200 || !bytes.Equal(w.Body.Bytes(), big) || w.Header().Get("Content-Type") != "application/octet-stream" {
		t.Fatalf("bajar el archivo grande: %d %d bytes", w.Code, w.Body.Len())
	}
	b = e.get(t, "/equipo/jig/versiones/v0.2").Body.String()
	for _, want := range []string{"Adjuntos", "app-linux.zip", "app-linux.zip.asc", "sin descargas"} {
		if !strings.Contains(b, want) {
			t.Fatalf("la versión no muestra %q", want)
		}
	}
	w = e.get(t, "/equipo/jig/versiones/v0.2/descargar/app-linux.zip")
	if w.Code != 200 || !bytes.Equal(w.Body.Bytes(), data) || w.Header().Get("Content-Type") != "application/zip" || w.Header().Get("X-Content-Type-Options") != "nosniff" || !strings.HasPrefix(w.Header().Get("Content-Disposition"), "attachment") {
		t.Fatalf("bajar el adjunto: %d %v", w.Code, w.Header())
	}
	sum := sha256.Sum256(data)
	if w.Header().Get("X-Checksum-SHA256") != hex.EncodeToString(sum[:]) {
		t.Fatal("la suma del encabezado no es la del archivo")
	}
	w = e.get(t, "/equipo/jig/versiones/v0.2/descargar/app-linux.zip.sha256")
	if w.Code != 200 || w.Body.String() != hex.EncodeToString(sum[:])+"  app-linux.zip\n" {
		t.Fatalf(".sha256 del adjunto: %d %q", w.Code, w.Body.String())
	}
	if !strings.Contains(e.get(t, "/equipo/jig/versiones/v0.2").Body.String(), "1 descarga") {
		t.Fatal("el contador de descargas no subió")
	}
	if !strings.Contains(e.get(t, "/equipo/jig/versiones").Body.String(), "app-linux.zip") {
		t.Fatal("la lista de versiones no muestra los adjuntos")
	}
	if w = e.postFiles(t, "/equipo/jig/versiones/v0.2/adjuntos", map[string][]byte{"app-linux.zip": data}); w.Code != http.StatusUnprocessableEntity || !strings.Contains(w.Body.String(), "Ya hay un adjunto") {
		t.Fatalf("subir un nombre repetido: %d", w.Code)
	}
	// El aviso nombra el archivo que no se guardó.
	if w = e.postFiles(t, "/equipo/jig/versiones/v0.2/adjuntos", map[string][]byte{"hueco.bin": {}}); w.Code != http.StatusUnprocessableEntity || !strings.Contains(w.Body.String(), "«hueco.bin» está vacío") {
		t.Fatalf("un adjunto vacío: %d", w.Code)
	}
	if w = e.postFiles(t, "/equipo/jig/versiones/v0.2/adjuntos", map[string][]byte{"suma.sha256": []byte("x")}); w.Code != http.StatusUnprocessableEntity || !strings.Contains(w.Body.String(), "No se guardó «suma.sha256»") {
		t.Fatalf("un nombre reservado: %d", w.Code)
	}
	if w = e.postFiles(t, "/equipo/jig/versiones/v0.2/adjuntos", map[string][]byte{}); w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("subir sin archivo: %d", w.Code)
	}
	if w = e.get(t, "/equipo/jig/versiones/v0.2/descargar/nada.bin"); w.Code != 404 {
		t.Fatalf("un adjunto que no existe: %d", w.Code)
	}
	i := strings.Index(b, "/adjuntos/")
	if i < 0 {
		t.Fatal("no hay formulario de borrado")
	}
	del := b[i : i+len("/adjuntos/")+36+len("/borrar")]
	if w = e.postForm(t, "/equipo/jig/versiones/v0.2"+del, url.Values{}); w.Code != http.StatusSeeOther {
		t.Fatalf("borrar adjunto: %d", w.Code)
	}
	if body := e.get(t, "/equipo/jig/versiones/v0.2").Body.String(); strings.Count(body, "/borrar") != 2 {
		t.Fatalf("debían quedar dos adjuntos con botón de borrar")
	}
	_ = io.Discard
}
