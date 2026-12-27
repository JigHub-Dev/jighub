package web_test

import (
	"net/http"
	"testing"
)

// Con sesión, `/` es Inicio y la galería sigue en su dirección; marcar como visto vuelve a Inicio.
func TestInicioEsLaPrimeraPagina(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	b := expect(t, e.get(t, "/"), http.StatusOK, `id="inicio-arriba"`, `href="/issues"`, `href="/propuestas"`, "Va bien.")
	nada(t, "/ con sesión", b, `class="gal-tema"`)
	arriba := expect(t, e.get(t, "/?trozo=arriba"), http.StatusOK, `id="inicio-arriba"`)
	nada(t, "el trozo de arriba", arriba, "<html")
	nada(t, "/?orden con sesión", body(e.get(t, "/?orden=movimiento")), `id="inicio-arriba"`)
	goesTo(t, e.cpost(t, "/", nil), "/")
}
