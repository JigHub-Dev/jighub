package web_test

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
)

func TestPlantillasDeDiscusionPorCategoria(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	e.get(t, "/equipo/jig/tronco")
	const (
		preguntas  = ".jighub/DISCUSSION_TEMPLATE/preguntas.md"
		ideas      = ".jighub/DISCUSSION_TEMPLATE/ideas.md"
		rota       = ".jighub/DISCUSSION_TEMPLATE/general.md"
		formulario = ".jighub/DISCUSSION_TEMPLATE/mostrar.yml"
	)
	lastJigd.mu.Lock()
	lastJigd.files = map[string]string{
		preguntas:  "---\nname: Pregunta\n---\n## Qué intentas\n",
		ideas:      "## Qué propones\n",
		rota:       "roto\x00",
		formulario: "body: []\n",
	}
	lastJigd.mu.Unlock()
	e.touchPaths(t, "jig", preguntas, ideas, rota, formulario)

	has := func(what, page string, wants ...string) {
		t.Helper()
		for _, w := range wants {
			if !strings.Contains(page, w) {
				t.Errorf("%s: falta %q", what, w)
			}
		}
	}
	page := expect(t, e.get(t, "/equipo/jig/discusiones/nueva?categoria=preguntas"), 200, ">## Qué intentas", "Cargar la plantilla", preguntas)
	if strings.Contains(page, "name: Pregunta") {
		t.Error("el encabezado no se copia")
	}
	// Una rota no impide abrir: el texto sale vacío y quien modera lee por qué.
	page = expect(t, e.get(t, "/equipo/jig/discusiones/nueva"), 200, "no se pudo leer", formulario)
	if strings.Contains(page, ">roto") {
		t.Error("lo que no es texto no se copia")
	}
	has("la lista lleva la categoría", e.get(t, "/equipo/jig/discusiones?categoria=ideas").Body.String(), "/equipo/jig/discusiones/nueva?categoria=ideas")

	send := func(code int, form url.Values) string {
		t.Helper()
		w := e.cpost(t, "/equipo/jig/discusiones", form)
		if w.Code != code {
			t.Fatalf("%v: %d", form, w.Code)
		}
		return body(w)
	}
	// Cambiar de categoría: una plantilla sin tocar se sustituye; lo escrito se queda y la otra se enseña aparte.
	has("sin tocar", send(http.StatusOK, url.Values{"usar_plantilla": {"1"}, "categoria": {"ideas"}, "titulo": {"Mi título"}, "texto": {"## Qué intentas\r\n"}}),
		">## Qué propones", `value="Mi título"`)
	page = send(http.StatusOK, url.Values{"usar_plantilla": {"1"}, "categoria": {"ideas"}, "texto": {"lo mío"}})
	has("con texto propio", page, ">lo mío", "cosas tuyas", "## Qué propones")

	// Un envío que no pasa vuelve con lo escrito, no con la plantilla.
	page = send(http.StatusUnprocessableEntity, url.Values{"categoria": {"preguntas"}, "titulo": {"ab"}, "texto": {"mi duda"}})
	has("título corto", page, ">mi duda", `value="ab"`, "entre 3 y 200")
	if strings.Contains(page, ">## Qué intentas") {
		t.Error("la plantilla pisó lo escrito")
	}
	has("sin texto", send(http.StatusUnprocessableEntity, url.Values{"categoria": {"preguntas"}, "titulo": {"Una duda"}}),
		`value="Una duda"`, ">## Qué intentas")

	if strings.Contains(e.get(t, "/equipo/jig/discusiones").Body.String(), "Una duda") {
		t.Error("nada de lo anterior abre una discusión")
	}
	send(http.StatusSeeOther, url.Values{"categoria": {"general"}, "titulo": {"Con la plantilla rota"}, "texto": {"se abre igual"}})
}
