package web_test

import (
	"net/http"
	"net/url"
	"regexp"
	"testing"
)

// Dos con «Editar» abierto sobre la misma etiqueta: el segundo no pisa lo que guardó el primero.
func TestEditarUnaEtiquetaNoPisaLaDeOtro(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	expect(t, e.postForm(t, "/equipo/jig/etiquetas", url.Values{"nombre": {"pisada"}, "color": {"2563eb"}}), http.StatusSeeOther)
	page := expect(t, e.get(t, "/equipo/jig/etiquetas"), 200)
	m := regexp.MustCompile(`action="(/equipo/jig/etiquetas/[0-9a-f-]+/editar)"[^>]*>\s*<input type="hidden" name="nombre_antes" value="pisada"`).FindStringSubmatch(page)
	if m == nil {
		t.Fatal("no hay formulario de edición")
	}
	save := func(desc string) url.Values {
		return url.Values{"nombre": {"pisada"}, "color": {"2563eb"}, "descripcion": {desc}, "nombre_antes": {"pisada"}, "descripcion_antes": {""}}
	}
	expect(t, e.postForm(t, m[1], save("De la primera.")), http.StatusSeeOther)
	expect(t, e.postForm(t, m[1], save("De la primera.")), http.StatusSeeOther) // doble clic: no es un choque
	expect(t, e.postForm(t, m[1], save("De la segunda.")), http.StatusConflict, "Alguien la cambió")
}
