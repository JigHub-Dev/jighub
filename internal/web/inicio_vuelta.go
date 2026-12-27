package web

import (
	"net/http"
	"strings"
)

// vuelveAInicio deja en Inicio a quien contesta en una de sus filas. El formulario lleva `volver` en la dirección a la que se
// envía, y la acción, que al terminar va a una página de su proyecto, vuelve aquí; el aviso que deja se lee en Inicio. A
// cualquier otro sitio (confirmar la identidad, entrar) se va igual. El cuerpo no se lee aquí: aún no se sabe quién envía.
func vuelveAInicio(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if to, ok := desdeInicio(r); ok {
			if parts := strings.SplitN(strings.TrimPrefix(r.URL.Path, "/"), "/", 3); len(parts) == 3 {
				w = &vueltaWriter{ResponseWriter: w, project: "/" + parts[0] + "/" + parts[1], to: to}
			}
		}
		next.ServeHTTP(w, r)
	})
}

// desdeInicio dice si lo que llega es el formulario de una fila de Inicio, y a qué Inicio vuelve.
func desdeInicio(r *http.Request) (to string, ok bool) {
	if r.Method != http.MethodPost || r.URL.RawQuery == "" {
		return "", false
	}
	to = r.URL.Query().Get("volver")
	return to, to == "/" || to == "/?todas=1"
}

type vueltaWriter struct {
	http.ResponseWriter
	project, to string
}

func (w *vueltaWriter) WriteHeader(code int) {
	if code == http.StatusSeeOther {
		if rest, ok := strings.CutPrefix(w.Header().Get("Location"), w.project); ok && (rest == "" || strings.ContainsRune("/#?", rune(rest[0]))) {
			w.Header().Set("Location", w.to)
		}
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *vueltaWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }
