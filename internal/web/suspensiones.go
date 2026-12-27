package web

import (
	"context"
	"net/http"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/idioma"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
)

// Suspender cuentas desde /moderacion (internal/accounts/suspension.go).

func init() {
	vbase.AuditText(audit.UserSuspended, textos.OrgHSuspAudito)
	vbase.AuditText(audit.UserUnsuspended, textos.OrgHSuspAuditoLevanto)
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, _ *http.ServeMux) {
		g.HandleFunc("POST /moderacion/suspender", s.adminOnly(s.suspendPost))
		g.HandleFunc("POST /moderacion/suspensiones/{handle}/levantar", s.adminOnly(s.unsuspendPost))
	})
}

func (s *Server) suspensionRows(ctx context.Context) ([]vbase.SuspensionRow, error) {
	rows, err := s.q.ListSuspensions(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]vbase.SuspensionRow, len(rows))
	for i, x := range rows {
		out[i] = vbase.SuspensionRow{Handle: x.Handle, Reason: x.Reason, At: x.SuspendedAt.Time}
	}
	return out, nil
}

func (s *Server) suspendPost(w http.ResponseWriter, r *http.Request, _ store.User, c accounts.Caller) {
	if !s.formOrFail(w, r) {
		return
	}
	u, err := s.accounts.Suspend(r.Context(), c, formVal(r, "cuenta"), formVal(r, "motivo"))
	ctx := r.Context()
	ok := textos.OrgHSuspHecha.T(ctx, u.Handle)
	if err == nil && s.accounts.AnyClosePending(r.Context()) {
		ok = textos.OrgHSuspHechaCerrando.T(ctx, u.Handle, textos.CuentasDatosCerrandoEnJig.T(ctx))
	}
	if err == nil && formVal(r, "ocultar_textos") != "" {
		var n int
		n, err = s.accounts.HideWritings(r.Context(), c, u.Handle)
		ok += textos.OrgHSuspOcultados.T(ctx, idioma.Numero(ctx, n))
	}
	s.finish(w, r, "/moderacion", err, ok)
}

func (s *Server) unsuspendPost(w http.ResponseWriter, r *http.Request, _ store.User, c accounts.Caller) {
	if !s.formOrFail(w, r) {
		return
	}
	u, err := s.accounts.Unsuspend(r.Context(), c, r.PathValue("handle"))
	s.finish(w, r, "/moderacion", err, textos.OrgHSuspLevantada.T(r.Context(), u.Handle))
}
