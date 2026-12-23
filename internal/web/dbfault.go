package web

import (
	"bytes"
	"encoding/json"
	"net/http"
	"strings"

	"jighub/internal/db"
	"jighub/internal/web/vistas/vtrabajo"
)

const (
	dbFaultHead   = "No pudimos consultar la base de datos"
	dbFaultDetail = "Es un fallo nuestro, no de la dirección ni de tu cuenta. Vuelve a cargar en unos segundos."
)

// dbGuard impide que un fallo de la base se presente como una respuesta sobre lo pedido: si alguna consulta de la petición
// falló, un «no existe», un «no puedes» o un «entra primero» no son de fiar y salen como 503 (db/fault.go). Si a alguna no le tocó
// conexión a tiempo, todo error sale como 503: el sitio está saturado y vale la pena reintentar.
func (s *Server) dbGuard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx, faulted := db.WatchFaults(r.Context())
		r = r.WithContext(ctx)
		next.ServeHTTP(&dbGuardWriter{ResponseWriter: w, s: s, r: r, faulted: faulted}, r)
	})
}

type dbGuardWriter struct {
	http.ResponseWriter
	s        *Server
	r        *http.Request
	faulted  func() bool
	replaced bool // ya se escribió el 503: lo que el manejador siga escribiendo se descarta
	wrote    bool
}

func (w *dbGuardWriter) unreliable(code int) bool {
	return code >= 400 && db.Busy(w.r.Context()) || w.untrustworthy(code) && w.faulted()
}

func (w *dbGuardWriter) untrustworthy(code int) bool {
	switch code {
	case http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound:
		return true
	case http.StatusSeeOther:
		to := w.Header().Get("Location")
		return to == "/entrar" || to == "/registro"
	}
	return false
}

func (w *dbGuardWriter) WriteHeader(code int) {
	if w.replaced {
		return
	}
	if w.wrote || !w.unreliable(code) {
		w.wrote = w.wrote || code >= 200
		w.ResponseWriter.WriteHeader(code)
		return
	}
	w.wrote, w.replaced = true, true
	h := w.Header()
	h.Del("Location")
	h.Del("Content-Length")
	h.Del("ETag")
	h.Del(accessHeader) // un «perdido» calculado con la base fallando borraría lo guardado en el navegador
	h.Set("Cache-Control", "no-store")
	h.Set("Retry-After", "5")
	h.Del(noticeHeader) // el motivo que se hubiera puesto partía de una consulta que falló
	if htmxWrite(w.r) {
		setNotice(w.ResponseWriter, w.r, dbFaultHead+". "+unsureNotice)
	} else {
		setNotice(w.ResponseWriter, w.r, dbFaultHead+". "+dbFaultDetail)
	}
	var body bytes.Buffer
	if p := w.r.URL.Path; strings.HasPrefix(p, "/api/") || strings.HasPrefix(p, "/scim/") || oauthMachinePath(p) {
		h.Set("Content-Type", "application/json; charset=utf-8")
		_ = json.NewEncoder(&body).Encode(map[string]any{"error": map[string]string{"code": "unavailable", "message": dbFaultDetail}})
	} else {
		h.Set("Content-Type", "text/html; charset=utf-8")
		vm := unreadSessionError(w.r, http.StatusServiceUnavailable, dbFaultHead, dbFaultDetail)
		if err := vtrabajo.ErrorPage(vm).Render(w.r.Context(), &body); err != nil {
			body.Reset()
			body.WriteString(dbFaultHead)
		}
	}
	w.ResponseWriter.WriteHeader(http.StatusServiceUnavailable)
	_, _ = w.ResponseWriter.Write(body.Bytes())
}

func (w *dbGuardWriter) Write(b []byte) (int, error) {
	if w.replaced {
		return len(b), nil
	}
	w.wrote = true
	return w.ResponseWriter.Write(b)
}

// Unwrap y Flush: la conexión sigue al alcance de http.ResponseController y de los flujos SSE.
func (w *dbGuardWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w *dbGuardWriter) Flush() {
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}
