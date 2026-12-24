package web

import (
	"context"
	"io"
	"maps"
	"net/http"
	"strings"
	"sync/atomic"

	"jighub/internal/tasks"
	"jighub/internal/textoentrada"
)

// Un carácter nulo o un byte que no es UTF-8, en la dirección o en un campo de texto de un formulario (y el nulo en un
// JSON), se contesta aquí con un 400, una vez para toda la web. Los formularios se miran según los va leyendo cada ruta, que así conserva sus plazos, su
// memoria y sus permisos: la lectura falla, se cancela el contexto para que nada se guarde y lo que la ruta fuera a
// responder se cambia por el aviso. Con htmx la página no cambia (envio.go) y sin él «Volver» regresa a lo escrito.

const (
	badTextHead    = "No se puede enviar ese texto"
	badTextDetail  = "Trae un carácter nulo o que no es texto válido (UTF-8); suele colarse al pegar la salida de un programa o un archivo binario. Quítalo y vuelve a enviar."
	badAddressHead = "Esa dirección no vale"
	badAddress     = "La dirección trae un carácter nulo o que no es texto válido (UTF-8): quítalo y vuelve a intentar."
)

// ownInput son las rutas de máquina, que contestan a su manera: la API ya lo mira (api/topes.go).
func ownInput(path string) bool {
	return strings.HasPrefix(path, "/api/") || path == "/mcp" || strings.HasPrefix(path, "/scim/") ||
		strings.HasPrefix(path, registryPrefix) || strings.HasPrefix(path, tasks.OutboxPrefix)
}

func (s *Server) badTextGate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if ownInput(r.URL.Path) {
			next.ServeHTTP(w, r)
			return
		}
		if !textoentrada.Valid(r.URL.Path) || !textoentrada.ValidEncoded(r.URL.RawQuery) {
			s.refuseText(w, r, badAddressHead, badAddress)
			return
		}
		ctx, cancel := context.WithCancel(r.Context())
		defer cancel()
		tw := &textWriter{ResponseWriter: w}
		original := r.Body
		ctype := r.Header.Get("Content-Type")
		// El JSON de quien avisa o pide un token desde fuera se deja como estaba: solo se mira el que manda la pantalla.
		if machinePath(r.URL.Path) && strings.HasPrefix(ctype, "application/json") {
			ctype = ""
		}
		body, form := textoentrada.Body(ctype, original, func() {
			tw.bad.Store(true)
			cancel()
		})
		if !form {
			next.ServeHTTP(w, r)
			return
		}
		before := w.Header().Clone()
		tw.refuse = func() {
			h := w.Header()
			clear(h)
			maps.Copy(h, before)
			// Que quien sube un archivo reciba la respuesta y no un corte de conexión.
			_, _ = io.Copy(io.Discard, io.LimitReader(original, 32<<20))
			s.refuseText(w, r, badTextHead, badTextDetail)
		}
		inner := r.WithContext(ctx)
		inner.Body = body
		next.ServeHTTP(tw, inner)
		if tw.bad.Load() {
			tw.replace()
		}
	})
}

func (s *Server) refuseText(w http.ResponseWriter, r *http.Request, head, detail string) {
	if wantsJSON(r) {
		s.writeJSON(w, http.StatusBadRequest, map[string]string{"error": detail})
		return
	}
	refuseEarly(w, r, http.StatusBadRequest, head, detail, detail)
}

// textWriter cambia por el aviso lo que la ruta vaya a responder después de leer un texto que no vale.
type textWriter struct {
	http.ResponseWriter
	bad      atomic.Bool
	refuse   func()
	sent     bool // ya salió la cabecera, la de la ruta o la del aviso
	replaced bool
}

// replace decide con la primera cabecera y dice si lo de la ruta se descarta.
func (w *textWriter) replace() bool {
	if !w.sent {
		w.sent = true
		if w.bad.Load() {
			w.replaced = true
			w.refuse()
		}
	}
	return w.replaced
}

func (w *textWriter) WriteHeader(code int) {
	if code < 200 || !w.replace() {
		w.ResponseWriter.WriteHeader(code)
	}
}

func (w *textWriter) Write(b []byte) (int, error) {
	if w.replace() {
		return len(b), nil
	}
	return w.ResponseWriter.Write(b)
}

// Unwrap y Flush: la conexión sigue al alcance de http.ResponseController.
func (w *textWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w *textWriter) Flush() {
	if f, ok := w.ResponseWriter.(http.Flusher); ok && !w.replace() {
		f.Flush()
	}
}
