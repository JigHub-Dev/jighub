package web

// Integridad de la instalación (`/admin/integridad`): si está lo que dice la base. Texto, con identificadores y sin nombres;
// con nombres sale en el servidor, con «jighub admin integridad».

import (
	"context"
	"fmt"
	"net/http"

	"jighub/internal/accounts"
	"jighub/internal/integridad"
	"jighub/internal/store"
)

const integrityPath = "/admin/integridad"

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, _ *http.ServeMux) {
		g.HandleFunc("GET "+integrityPath, s.adminOnly(s.adminIntegrity))
	})
}

// SetIntegrity conecta la comprobación: la enseñan /admin y la API.
func (s *Server) SetIntegrity(f func(context.Context) integridad.Informe) {
	s.integrity = f
	s.api.SetIntegrity(f)
}

func (s *Server) adminIntegrity(w http.ResponseWriter, r *http.Request, _ store.User, _ accounts.Caller) {
	if s.integrity == nil {
		s.notFound(w, r)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), supportTimeout)
	defer cancel()
	inf := s.integrity(ctx)
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-store")
	integridad.EscribirEn(r.Context(), w, inf, false)
	if inf.Complete {
		return
	}
	// No dio tiempo: si alguien la corrió en segundo plano, esa sí llegó hasta el final.
	if g, err := integridad.Ultimo(r.Context(), s.q); err != nil {
		s.logErr(r, err)
	} else if g != nil {
		fmt.Fprintf(w, "\nÚltima comprobación en segundo plano (%s UTC):\n", g.FinishedAt.UTC().Format("2006-01-02 15:04")) // idioma: no
		integridad.EscribirEn(r.Context(), w, g.Report, false)
	}
}
