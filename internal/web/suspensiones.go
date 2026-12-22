package web

import (
	"context"
	"net/http"
	"strconv"
	"time"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/store"
)

// Suspender cuentas desde /moderacion (internal/accounts/suspension.go). Pide «confirma que eres tú».

// SuspensionRow es una cuenta suspendida.
type SuspensionRow struct {
	Handle, Reason string
	At             time.Time
}

func init() {
	auditLabels[audit.UserSuspended] = "Suspendió una cuenta"
	auditLabels[audit.UserUnsuspended] = "Levantó una suspensión"
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, _ *http.ServeMux) {
		g.HandleFunc("POST /moderacion/suspender", s.adminOnly(s.fresh(s.suspendPost)))
		g.HandleFunc("POST /moderacion/suspensiones/{handle}/levantar", s.adminOnly(s.fresh(s.unsuspendPost)))
	})
}

func (s *Server) suspensionRows(ctx context.Context) ([]SuspensionRow, error) {
	rows, err := s.q.ListSuspensions(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]SuspensionRow, len(rows))
	for i, x := range rows {
		out[i] = SuspensionRow{Handle: x.Handle, Reason: x.Reason, At: x.SuspendedAt.Time}
	}
	return out, nil
}

func (s *Server) suspendPost(w http.ResponseWriter, r *http.Request, _ store.User, c accounts.Caller) {
	if !s.formOrFail(w, r) {
		return
	}
	u, err := s.accounts.Suspend(r.Context(), c, formVal(r, "cuenta"), formVal(r, "motivo"))
	ok := "Cuenta @" + u.Handle + " suspendida: sin sesiones ni tokens, con sus agentes y aplicaciones cortados y sus proyectos en privado."
	if err == nil && s.accounts.AnyClosePending(r.Context()) {
		ok = "Cuenta @" + u.Handle + " suspendida. " + closingInJig
	}
	if err == nil && formVal(r, "ocultar_textos") != "" {
		var n int
		n, err = s.accounts.HideWritings(r.Context(), c, u.Handle)
		ok += " Textos ocultados en proyectos ajenos: " + strconv.Itoa(n) + "."
	}
	s.finish(w, r, "/moderacion", err, ok)
}

func (s *Server) unsuspendPost(w http.ResponseWriter, r *http.Request, _ store.User, c accounts.Caller) {
	if !s.formOrFail(w, r) {
		return
	}
	u, err := s.accounts.Unsuspend(r.Context(), c, r.PathValue("handle"))
	s.finish(w, r, "/moderacion", err, "Suspensión de @"+u.Handle+" levantada. Sus proyectos vuelven a verse como antes; tendrá que crear tokens nuevos, y quien usaba sus aplicaciones, volver a autorizarlas.")
}
