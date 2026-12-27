package web

import (
	"context"
	"net/http"

	"jighub/internal/accounts"
	"jighub/internal/idioma"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
)

// Interruptor del registro dinámico de clientes OAuth en el panel de la instalación.

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, _ *http.ServeMux) {
		g.HandleFunc("POST /admin/oauth/registro", s.adminOnly(s.adminOAuthRegistration))
	})
}

func (s *Server) oauthRegistrationVM(ctx context.Context) vbase.OAuthRegVM {
	vm := vbase.OAuthRegVM{Open: s.oauth.DynamicRegistrationOpen(ctx), Forced: s.cfg.OAuthDynamic != nil}
	if n, err := s.q.CountDynamicOAuthApps(ctx); err == nil {
		vm.Clients = int(n)
	}
	return vm
}

func (s *Server) adminOAuthRegistration(w http.ResponseWriter, r *http.Request, _ store.User, c accounts.Caller) {
	if !s.formOrFail(w, r) {
		return
	}
	if s.cfg.OAuthDynamic != nil {
		s.finish(w, r, "/admin", textos.EntregaFFijo(errString(textos.EntregaFOauthFijado.En(idioma.ES)), textos.EntregaFOauthFijado), "")
		return
	}
	open := r.PostFormValue("abrir") == "1"
	msg := textos.EntregaFOauthCerrado.T(r.Context())
	if open {
		msg = textos.EntregaFOauthAbierto.T(r.Context())
	}
	s.finish(w, r, "/admin", s.accounts.SetOAuthRegistration(r.Context(), c, open), msg)
}
