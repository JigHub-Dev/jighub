package mcpsrv

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"jighub/internal/api"
)

// /mcp escribe por las rutas de la API, así que cada herramienta que escribe hereda la clase de agente de su ruta. Aquí se
// comprueba que ninguna escribe en una ruta sin clasificar; que la tabla `herramientas` dice lo que de verdad escribe lo
// comprueba TestCadaHerramientaDeclaraLoQueEscribe.
func TestCadaHerramientaQueEscribeTieneClaseDeAgente(t *testing.T) {
	mux := http.NewServeMux()
	for pattern := range api.AgentClasses {
		mux.Handle(pattern, http.NotFoundHandler())
	}
	for name, h := range herramientas {
		for _, write := range h.escribe {
			method, path, _ := strings.Cut(write, " ")
			if method == http.MethodGet {
				continue
			}
			if _, pattern := mux.Handler(httptest.NewRequest(method, path, nil)); pattern == "" {
				t.Errorf("%s escribe en %s, que no tiene clase de agente (api.AgentClasses)", name, write)
			}
		}
	}
}
