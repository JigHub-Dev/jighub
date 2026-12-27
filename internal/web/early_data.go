package web

// Una petición que llega en los datos tempranos de TLS 1.3 (0-RTT) se puede repetir: quien la capture puede volver a mandarla.
// El proxy que la recibió así la marca con «Early-Data: 1» (RFC 8470). Solo se atiende si repetirla no hace nada: leer sin
// sesión ni credencial un archivo fijo o las páginas de entrada. A lo demás se contesta 425 y el navegador la repite ya con la
// conexión cerrada.

import (
	"net/http"
	"strings"
)

func earlyData(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Early-Data") != "" && !replayable(r) {
			w.Header().Set("Cache-Control", "no-store")
			w.WriteHeader(http.StatusTooEarly)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// replayable es una lista de lo que sí, a propósito: una ruta nueva no entra sola.
func replayable(r *http.Request) bool {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		return false
	}
	// Con sesión, leer puede anotar cosas (lo último visto, el uso de la sesión).
	if r.Header.Get("Cookie") != "" || r.Header.Get("Authorization") != "" || r.URL.RawQuery != "" {
		return false
	}
	p := r.URL.Path
	return p == "/" || p == "/explorar" || strings.HasPrefix(p, "/static/")
}
