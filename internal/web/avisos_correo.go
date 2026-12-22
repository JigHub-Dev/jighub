package web

import (
	"net/http"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/store"
)

// Confirmación de la dirección de correo de avisos (docs/CUENTAS-Y-PERMISOS.md, «Cambiar la dirección de correo»).

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, _ *http.ServeMux) {
		g.HandleFunc("GET /ajustes/avisos/confirmar", s.acct(s.emailConfirmForm))
		g.HandleFunc("POST /ajustes/avisos/confirmar", s.acct(s.emailConfirm))
		g.HandleFunc("POST /ajustes/avisos/cancelar-correo", s.acct(s.emailCancel))
	})
	for k, v := range map[string]string{
		audit.AccountEmailChangeRequested: "Pidió cambiar la dirección de correo",
		audit.AccountEmailChanged:         "Cambió la dirección de correo",
		audit.AccountEmailChangeCancelled: "Canceló el cambio de dirección de correo",
	} {
		auditLabels[k] = v
	}
}

// EmailConfirmVM es la pantalla a la que lleva el enlace de confirmación.
type EmailConfirmVM struct {
	Page
	Email string
	Token string
}

// El GET no gasta el enlace (los filtros de correo abren los enlaces antes que la persona): confirma el botón.
func (s *Server) emailConfirmForm(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	noStore(w)
	token := r.URL.Query().Get("t")
	email, err := s.accounts.CheckEmailToken(r.Context(), c, token)
	if err != nil {
		s.finish(w, r, "/ajustes/avisos", err, "")
		return
	}
	s.render(w, r, http.StatusOK, emailConfirmPage(EmailConfirmVM{
		Page:  s.pageFor(w, r, u, "Confirmar dirección", "ajustes", Crumb{Label: "Ajustes"}, Crumb{Label: "Avisos", Href: "/ajustes/avisos"}),
		Email: email, Token: token,
	}))
}

func (s *Server) emailConfirm(w http.ResponseWriter, r *http.Request, _ store.User, c accounts.Caller) {
	if !s.formOrFail(w, r) {
		return
	}
	err := s.accounts.ConfirmNoticeEmail(r.Context(), c, formVal(r, "t"))
	s.finish(w, r, "/ajustes/avisos", err, "Dirección confirmada.")
}

func (s *Server) emailCancel(w http.ResponseWriter, r *http.Request, _ store.User, c accounts.Caller) {
	s.finish(w, r, "/ajustes/avisos", s.accounts.CancelNoticeEmail(r.Context(), c), "Cambio cancelado: el enlace ya no sirve.")
}
