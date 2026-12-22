package web

import (
	"io"
	"net/http"

	"jighub/internal/web/static"
)

// El marco de los diagramas Mermaid. Mermaid escribe `<style>` y `style=` dentro de sus SVG, que la CSP de las páginas
// prohíbe. En vez de abrirla, cada diagrama se dibuja en un <iframe sandbox="allow-scripts"> (sin allow-same-origin: origen
// opaco, sin cookies ni DOM de jighub) que carga esta página, con su propia CSP:
//
//   - default-src 'none': ni peticiones (connect-src), ni imágenes, ni fuentes, ni más marcos;
//   - script-src: solo los dos archivos del paquete propio, por su dirección exacta;
//   - style-src 'unsafe-inline': lo que Mermaid necesita, y solo aquí;
//   - sandbox allow-scripts: también si alguien abre la dirección a mano;
//   - frame-ancestors 'self': solo la enmarca jighub.
//
// El texto del diagrama llega por postMessage (web/src/islands/diagrama.js) y el marco devuelve su alto. La CSP de la página
// de fuera (frame-src 'self') impide además que el marco navegue a otro sitio.
const diagramFramePath = "/static/marco/diagrama"

func (s *Server) diagramFrame(w http.ResponseWriter, _ *http.Request) {
	mermaid, glue := static.URL("marco-mermaid.js"), static.URL("marco-diagrama.js")
	h := w.Header()
	h.Set("Content-Security-Policy", "default-src 'none'; script-src "+s.origin+mermaid+" "+s.origin+glue+
		"; style-src 'unsafe-inline'; base-uri 'none'; form-action 'none'; frame-ancestors 'self'; sandbox allow-scripts")
	h.Set("X-Frame-Options", "SAMEORIGIN")
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Cache-Control", "no-cache")
	_, _ = io.WriteString(w, `<!DOCTYPE html>
<html lang="es">
<head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1"><meta name="robots" content="noindex"><title>Diagrama</title>
<style>body{margin:0;padding:12px;overflow:hidden}#d{overflow-x:auto}#d svg{display:block;margin:0 auto}</style></head>
<body>
<div id="d"></div>
<script src="`+mermaid+`"></script>
<script src="`+glue+`"></script>
</body>
</html>
`)
}
