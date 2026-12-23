package web_test

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// Una propuesta entra en un hito: sale en su columna, en la página del hito y en la búsqueda, y pasa con lo abierto al
// cerrarlo (docs/diseno/HITOS.md).
func TestHitoDeUnaPropuesta(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	base := "/equipo/jig"
	e.post(t, base+"/hitos", url.Values{"titulo": {"v1"}, "fecha": {""}, "descripcion": {""}}, nil)
	first := e.lastID(t, "milestones")
	e.post(t, base+"/hitos", url.Values{"titulo": {"v2"}, "fecha": {""}, "descripcion": {""}}, nil)
	second := e.lastID(t, "milestones")
	w := e.postForm(t, base+"/propuestas", url.Values{"titulo": {"zzguia"}, "descripcion": {""}, "modo": {"archivo"}, "ruta": {"docs/guia.md", "", ""}, "contenido": {"# Guía\n", "", ""}})
	if w.Code != http.StatusSeeOther {
		t.Fatalf("crear: %d", w.Code)
	}

	if w := e.postForm(t, base+"/propuestas/1/hito", url.Values{"hito": {first}}); w.Code != http.StatusSeeOther {
		t.Fatalf("poner: %d", w.Code)
	}
	expect(t, e.get(t, base+"/propuestas/1"), http.StatusOK, "/hitos/"+first, "puso en el hito «v1»")
	expect(t, e.get(t, base+"/hitos/"+first), http.StatusOK, "zzguia", "1 abierta, 0 unidas")
	if b := body(e.get(t, base+"/propuestas?q="+url.QueryEscape("hito:v1"))); !strings.Contains(b, "zzguia") {
		t.Error("hito:v1 no la encuentra")
	}
	if b := body(e.get(t, base+"/propuestas?q="+url.QueryEscape("is:abierta no:hito"))); strings.Contains(b, "zzguia") {
		t.Error("no:hito la trae teniendo hito")
	}
	// Un hito de otro sitio (o que no existe) no se pone.
	e.postForm(t, base+"/propuestas/1/hito", url.Values{"hito": {"00000000-0000-0000-0000-000000000001"}})
	expect(t, e.get(t, base+"/propuestas/1"), http.StatusOK, "/hitos/"+first)

	// Cerrar pasando lo abierto se la lleva al otro hito, aunque no tenga issues.
	if w := e.post(t, base+"/hitos/"+first+"/estado", url.Values{"accion": {"cerrar"}, "abiertas": {second}}, nil); w.Code != http.StatusSeeOther {
		t.Fatalf("cerrar: %d", w.Code)
	}
	expect(t, e.get(t, base+"/hitos/"+second), http.StatusOK, "zzguia")
	e.postForm(t, base+"/propuestas/1/hito", url.Values{"hito": {""}})
	if b := body(e.get(t, base+"/hitos/"+second)); strings.Contains(b, "zzguia") {
		t.Error("al quitarle el hito sigue en su página")
	}
}
