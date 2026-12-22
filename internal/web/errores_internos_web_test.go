package web_test

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"jighub/internal/diseno"
)

func TestSinResultadosYRechazoConservanLoEscrito(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	b := expect(t, e.get(t, "/equipo/jig/discusiones?q=noexiste"), http.StatusOK, "Ninguna discusión coincide", "Quitar filtros")
	if strings.Contains(b, "Todavía no hay discusiones aquí") {
		t.Error("un filtro sin resultados no dice que no hay ninguna")
	}
	w := e.post(t, "/ajustes/perfil/diseno", url.Values{"accion": {"guardar"}, "modo": {"codigo"}, "html": {"marca-escrita " + strings.Repeat("a", diseno.MaxSource)}, "css": {""}}, nil)
	expect(t, w, http.StatusUnprocessableEntity, "tus cambios siguen en el formulario", "marca-escrita")
}
