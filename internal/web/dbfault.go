package web

import (
	"bytes"
	"encoding/json"
	"net/http"
	"strings"

	"jighub/internal/db"
	"jighub/internal/idioma"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vtrabajo"
)

// El español es lo que contestan la API y SCIM; la web lo enseña en el idioma de quien mira.
var (
	dbFaultHead   = textos.IssuesNBaseTitulo.En(idioma.ES)
	dbFaultDetail = textos.IssuesNBaseDetalle.En(idioma.ES)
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
	head, detail := textos.IssuesNBaseTitulo.T(w.r.Context()), textos.IssuesNBaseDetalle.T(w.r.Context())
	if htmxWrite(w.r) {
		setNotice(w.ResponseWriter, w.r, head+". "+textos.IssuesNAvisoSinSaber.T(w.r.Context()))
	} else {
		setNotice(w.ResponseWriter, w.r, head+". "+detail)
	}
	var body bytes.Buffer
	if p := w.r.URL.Path; strings.HasPrefix(p, "/api/") || strings.HasPrefix(p, "/scim/") || oauthMachinePath(p) {
		h.Set("Content-Type", "application/json; charset=utf-8")
		_ = json.NewEncoder(&body).Encode(map[string]any{"error": map[string]string{"code": "unavailable", "message": apiSpoken(w.r, http.StatusServiceUnavailable, dbFaultDetail)}})
	} else {
		h.Set("Content-Type", "text/html; charset=utf-8")
		vm := unreadSessionError(w.r, http.StatusServiceUnavailable, head, detail)
		if err := vtrabajo.ErrorPage(vm).Render(w.r.Context(), &body); err != nil {
			body.Reset()
			body.WriteString(head)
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
