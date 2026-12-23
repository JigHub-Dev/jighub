package web_test

import (
	"html"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

const rdPreview = "/equipo/jig/vista-previa-archivo"

func rdForm(ruta, contenido string) url.Values {
	return url.Values{"base": {"2"}, "ruta": {ruta}, "contenido": {contenido}}
}

func TestReadmeVistaPreviaSaneaYResuelveEnlaces(t *testing.T) {
	e, toy := newEdEnv(t)
	src := "# Hola\n\n<script>alert(1)</script>\n<img src=\"/README.md\" onerror=\"alert(2)\">\n\n[guía](guia.md) [mal](javascript:alert(3))\n"
	w := e.postForm(t, rdPreview, rdForm("docs/README.md", src))
	b := expect(t, w, 200, "Hola", `href="/equipo/jig/archivo/@2/docs/guia.md"`, `src="/equipo/jig/crudo/@2/README.md"`)
	for _, bad := range []string{"<script", "onerror", "javascript:", "<html"} {
		if strings.Contains(b, bad) {
			t.Errorf("la vista previa no debe llevar %q: %s", bad, b)
		}
	}
	if got := w.Header().Get("Cache-Control"); got != "no-store" {
		t.Errorf("Cache-Control: %q", got)
	}
	if n := toy.lands(); n != 0 {
		t.Errorf("la vista previa no debe escribir en jig: %d", n)
	}
}

func TestReadmeVistaPreviaExigeSesionOrigenRutaYTope(t *testing.T) {
	e, _ := newEdEnv(t)
	expect(t, e.postForm(t, rdPreview, rdForm("a.go", "# x")), 422, "La vista previa es para Markdown")
	expect(t, e.postForm(t, rdPreview, rdForm("../README.md", "# x")), 422)
	expect(t, e.postForm(t, rdPreview, rdForm("README.md", strings.Repeat("a", 512<<10+1))), 413, "512 KiB")
	if w := e.post(t, rdPreview, rdForm("README.md", "# x"), map[string]string{"origin": "https://evil.example"}); w.Code != http.StatusForbidden {
		t.Errorf("otro origen: %d", w.Code)
	}
	e.cookie = nil
	if w := e.postForm(t, rdPreview, rdForm("README.md", "# secreto-anonimo")); w.Code == http.StatusOK || strings.Contains(body(w), "secreto-anonimo") {
		t.Errorf("sin sesión: %d", w.Code)
	}
}

func TestReadmeEditorPintaLaVistaYLaEnviaSinJavaScript(t *testing.T) {
	e, toy := newEdEnv(t)
	expect(t, e.get(t, "/equipo/jig/editar/README.md"), 200, "ed-readme-activo", "Vista previa", `data-bloque=`, "Imagen por tema", "Un proyecto.</p>")
	if b := body(e.get(t, "/equipo/jig/editar/a.go")); strings.Contains(b, "data-readme") {
		t.Error("un .go no lleva vista previa")
	}
	f := edForm("vista", 2, edHash(edR1), "README.md", "README.md", "# Otro\n\n**negrita**\n", "")
	expect(t, e.postForm(t, "/equipo/jig/editar", f), 200, "<strong>negrita</strong>")
	if n := toy.lands(); n != 0 {
		t.Errorf("la vista previa no debe escribir en jig: %d", n)
	}
}

func TestReadmePlantillas(t *testing.T) {
	e, _ := newEdEnv(t)
	expect(t, e.get(t, "/equipo/jig/crear/"), 200, `name="plantilla" value="biblioteca"`, "Aplicación", "Herramienta de línea de comandos")
	for id, anchor := range map[string]string{"biblioteca": "u-instalar", "aplicacion": "u-empezar", "herramienta": "u-instalar"} {
		f := edForm("", 2, "", "", "docs/", "", "")
		f.Set("plantilla", id)
		b := expect(t, e.postForm(t, "/equipo/jig/editar", f), 200, `value="docs/README.md"`, "jh-hero", "jh-columns", `id="`+anchor+`"`)
		// Cada ancla de los botones tiene su encabezado, y la plantilla no trae imágenes que salgan rotas.
		for _, part := range strings.Split(b, `href="#u-`)[1:] {
			anchor, _, _ := strings.Cut(part, `"`)
			if !strings.Contains(b, `id="u-`+anchor+`"`) {
				t.Errorf("%s: el ancla #%s no lleva a ningún sitio", id, anchor)
			}
		}
		if _, view, _ := strings.Cut(b, "data-vista-salida hx-disable>"); strings.Contains(view[:strings.Index(view, "ed-vista-vacia")], "<img") {
			t.Errorf("%s: la plantilla pinta una imagen que no existe", id)
		}
	}
	f := edForm("", 2, edHash(edR1), "README.md", "README.md", "ya escrito", "")
	f.Set("plantilla", "biblioteca")
	expect(t, e.postForm(t, "/equipo/jig/editar", f), 422, "ya tiene texto", "ya escrito")
}

// El tope general de los formularios (256 KiB) no debe recortar el editor, que admite archivos de hasta 1 MiB.
func TestReadmeGrandeCabeEnElEditor(t *testing.T) {
	e, _ := newEdEnv(t)
	big := strings.Repeat("palabra suelta\n", 30000) // 450 KiB
	expect(t, e.postForm(t, rdPreview, rdForm("README.md", big)), 200, "palabra suelta")
	expect(t, e.postForm(t, "/equipo/jig/editar", edForm("vista", 2, edHash(edR1), "README.md", "README.md", big, "")), 200, "palabra suelta")
}

// Cada botón de bloque inserta algo cuyo texto se ve en la vista: el HTML escrito a mano todavía no se pinta.
func TestReadmeBloquesSeVenEnLaVista(t *testing.T) {
	e, _ := newEdEnv(t)
	page := body(e.get(t, "/equipo/jig/editar/README.md"))
	parts := strings.Split(page, `data-bloque="`)[1:]
	want := []string{"Nombre del proyecto", "Saber más", "Segunda columna", "Segunda tarjeta", "Pantalla principal", "Ver los detalles", "alerta-nota", "<table", "Describe lo que se ve"} // las capturas del ejemplo no están en el tronco: la vista lo avisa
	if len(parts) != len(want) {
		t.Fatalf("bloques: %d", len(parts))
	}
	for i, part := range parts {
		block, _, _ := strings.Cut(part, `"`)
		b := expect(t, e.postForm(t, rdPreview, rdForm("README.md", html.UnescapeString(block))), 200, want[i])
		if strings.Contains(b, "&lt;") {
			t.Errorf("bloque %d: quedó HTML sin interpretar: %s", i, b)
		}
	}
}
