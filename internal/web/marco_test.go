package web

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"jighub/internal/config"
	"jighub/internal/web/static"
)

// El marco de los diagramas es la única página que admite estilos en línea, y a cambio no puede pedir nada ni ejecutar más
// que sus dos archivos; la CSP de las demás páginas no se abre.
func TestDiagramFrameHeaders(t *testing.T) {
	s := testServer(config.Config{})
	mux := http.NewServeMux()
	mux.Handle("GET /static/", http.StripPrefix("/static/", static.Handler()))
	mux.HandleFunc("GET "+diagramFramePath, s.diagramFrame)
	mux.HandleFunc("GET /{$}", ok200)
	get := func(path string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		s.security(mux).ServeHTTP(w, req("GET", path, "203.0.113.9:1", nil))
		return w
	}

	frame := get(diagramFramePath)
	mermaid, glue := static.URL("marco-mermaid.js"), static.URL("marco-diagrama.js")
	want := "default-src 'none'; script-src https://jighub.test" + mermaid + " https://jighub.test" + glue +
		"; style-src 'unsafe-inline'; base-uri 'none'; form-action 'none'; frame-ancestors 'self'; sandbox allow-scripts"
	if got := frame.Header().Get("Content-Security-Policy"); got != want {
		t.Errorf("CSP del marco: %q", got)
	}
	if frame.Code != 200 || frame.Header().Get("X-Frame-Options") != "SAMEORIGIN" {
		t.Errorf("marco: %d, X-Frame-Options=%q", frame.Code, frame.Header().Get("X-Frame-Options"))
	}
	for _, src := range []string{mermaid, glue} {
		if !strings.Contains(frame.Body.String(), `<script src="`+src+`"></script>`) {
			t.Errorf("falta %s en el marco", src)
		}
		a := get(src)
		// El marco tiene un origen opaco: con CORP same-origin el navegador no ejecutaría sus propios scripts.
		if a.Code != 200 || a.Header().Get("Cross-Origin-Resource-Policy") != "cross-origin" {
			t.Errorf("%s: %d CORP=%q", src, a.Code, a.Header().Get("Cross-Origin-Resource-Policy"))
		}
	}

	page := get("/")
	csp := page.Header().Get("Content-Security-Policy")
	if !strings.Contains(csp, "frame-src 'self'") || !strings.Contains(csp, "frame-ancestors 'none'") || !strings.Contains(csp, "style-src 'self';") || strings.Contains(csp, "unsafe") {
		t.Errorf("CSP de las páginas: %q", csp)
	}
	if page.Header().Get("X-Frame-Options") != "DENY" {
		t.Error("las páginas no se enmarcan")
	}
	if islands := static.Islands(); strings.Contains(islands, "marco-") || !strings.Contains(islands, `"diagrama"`) {
		t.Errorf("islas: %s", islands)
	}
}
