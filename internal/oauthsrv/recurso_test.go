package oauthsrv

import "testing"

// Los parámetros que eligen herramientas no hacen de /mcp otro recurso; cualquier otro, sí.
func TestElRecursoMCPConConjuntosEsElMismo(t *testing.T) {
	s := &Service{Issuer: "https://hub.example.com"}
	for _, in := range []string{"https://hub.example.com/mcp?toolsets=codigo,issues", "https://hub.example.com/mcp/?readonly=1"} {
		got, err := s.checkResource([]string{in})
		if err != nil || got != s.MCPResource() {
			t.Errorf("%s: %q %v", in, got, err)
		}
	}
	for _, in := range []string{"https://hub.example.com/mcp?otra=1", "https://hub.example.com/api/v1?toolsets=codigo", "https://otro.example/mcp?toolsets=codigo"} {
		if _, err := s.checkResource([]string{in}); err == nil {
			t.Errorf("%s: se aceptó", in)
		}
	}
}
