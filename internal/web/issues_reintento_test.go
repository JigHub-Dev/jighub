package web_test

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// Un envío que no pasa no pierde lo escrito ni deja cosas a medias.
func TestIssueFormsKeepWhatWasWritten(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	base := "/equipo/jig/issues"

	// Un asignado que no existe no abre el issue.
	w := e.post(t, base, url.Values{"titulo": {"Uno"}, "plantilla": {"-"}, "body": {"texto"}, "asignado": {"nadie-asi"}}, nil)
	expect(t, w, http.StatusUnprocessableEntity, "texto")
	expect(t, e.get(t, base), http.StatusOK, "Todavía no hay issues")

	// Respuestas de una plantilla que ya no está: no se abre un issue vacío.
	w = e.post(t, base, url.Values{"titulo": {"Uno"}, "plantilla": {"ya-no-esta"}, "campo_que-paso": {"mucho texto"}}, nil)
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("plantilla ausente: %d", w.Code)
	}
	expect(t, e.get(t, base), http.StatusOK, "Todavía no hay issues")

	// Un hito repetido vuelve con lo escrito.
	e.post(t, "/equipo/jig/hitos", url.Values{"titulo": {"v1"}}, nil)
	w = e.post(t, "/equipo/jig/hitos", url.Values{"titulo": {"v1"}, "descripcion": {"lo que entra en la entrega"}, "fecha": {"2027-02-01"}}, nil)
	expect(t, w, http.StatusUnprocessableEntity, "Ya hay un hito con ese título.", "lo que entra en la entrega", `value="2027-02-01"`)

	// Una etiqueta repetida vuelve con lo escrito.
	e.post(t, "/equipo/jig/etiquetas", url.Values{"nombre": {"frontal"}, "color": {"2563eb"}}, nil)
	w = e.post(t, "/equipo/jig/etiquetas", url.Values{"nombre": {"frontal"}, "color": {"2563eb"}, "descripcion": {"todo lo de la web"}}, nil)
	to := w.Header().Get("Location")
	if w.Code != http.StatusSeeOther || !strings.Contains(to, "descripcion=todo") {
		t.Fatalf("etiqueta repetida: %d %s", w.Code, to)
	}
	path, _, _ := strings.Cut(to, "#")
	expect(t, e.get(t, path), http.StatusOK, `value="todo lo de la web"`)

	// Más allá de la última página se ve la última.
	e.post(t, base, url.Values{"titulo": {"Solo uno"}, "plantilla": {"-"}}, nil)
	expect(t, e.get(t, base+"?q=is%3Aopen&pagina=900000000"), http.StatusOK, "Solo uno")
}
