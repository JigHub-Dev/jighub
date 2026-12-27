package web

// Correo de prueba desde Administración (`POST /admin/correo/probar`): comprueba el servidor de correo y manda un mensaje a
// la cuenta que lo pide, nunca a otra dirección. Es lo de «jighub admin comprobar --correo» sin entrar en el servidor.

import (
	"context"
	"log/slog"
	"net/http"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/comprobar"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
)

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, _ *http.ServeMux) {
		g.HandleFunc("POST /admin/correo/probar", s.adminOnly(s.adminMailTest))
	})
	vbase.AuditText(audit.MailTested, textos.EntregaBProboCorreo)
}

// SetMailTest conecta la prueba: la usan /admin y la API. Recibe la dirección de quien la pide.
func (s *Server) SetMailTest(f func(context.Context, string) []comprobar.Resultado) {
	s.mailTest = f
	s.api.SetMailTest(f)
}

func (s *Server) adminMailTest(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	if s.mailTest == nil {
		s.notFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-store")
	to := ""
	if u.Email != nil {
		to = *u.Email
	}
	if to == "" {
		_, _ = w.Write([]byte(textos.EntregaBSinCorreo.T(r.Context()) + "\n"))
		return
	}
	ev := audit.Event{Action: audit.MailTested, ResourceKind: "instance", ResourceID: "correo", IP: c.IP}
	if err := audit.Write(r.Context(), s.q, ev.By(c.Actor)); err != nil {
		slog.WarnContext(r.Context(), "correo de prueba: no se pudo anotar", "error", err)
	}
	comprobar.InformeEn(r.Context(), w, s.mailTest(r.Context(), to))
}
