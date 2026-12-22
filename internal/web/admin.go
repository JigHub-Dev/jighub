package web

import (
	"net/http"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/store"
)

// adminOnly deja pasar solo al administrador de la instalación (authz.InstanceRead). Para los demás la ruta no existe.
func (s *Server) adminOnly(h acctFn) http.HandlerFunc {
	return s.acct(func(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
		if !s.authz.Can(r.Context(), c.Actor, authz.InstanceRead, authz.Resource{Kind: authz.KindInstance}) {
			s.notFound(w, r)
			return
		}
		h(w, r, u, c)
	})
}
