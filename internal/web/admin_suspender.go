package web

// Suspender varias cuentas a la vez desde /admin/cuentas, para las altas en masa. Primero enseña cuáles y pide el motivo; con
// la confirmación, las suspende una a una (accounts.Suspend): un fallo en una no detiene las demás.

import (
	"context"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"jighub/internal/accounts"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vadmin"
)

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, _ *http.ServeMux) {
		g.HandleFunc("POST /admin/cuentas/suspender", s.adminOnly(s.adminSuspendMany))
	})
}

func (s *Server) adminSuspendMany(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	if !s.formOrFail(w, r) {
		return
	}
	back := adminBackTo(r)
	var handles []string
	for _, h := range r.PostForm["cuenta"] {
		if h = strings.TrimSpace(h); h != "" && !slices.Contains(handles, h) {
			handles = append(handles, h)
		}
	}
	if len(handles) == 0 {
		s.finish(w, r, back, errString(textos.OrgACheckOne.T(r.Context())), "")
		return
	}
	if len(handles) > accounts.AdminPageSize {
		s.finish(w, r, back, errString(textos.OrgASuspendMax.T(r.Context(), strconv.Itoa(accounts.AdminPageSize))), "")
		return
	}
	reason := formVal(r, "motivo")
	if formVal(r, "confirmar") != "si" || reason == "" {
		vm := vadmin.AdminSuspendVM{Page: s.adminPage(w, r, u, textos.OrgASuspendTitle.T(r.Context()), textos.OrgAAccounts.T(r.Context())), Handles: handles, Return: back}
		status := http.StatusOK
		if formVal(r, "confirmar") == "si" {
			vm.Error, status = textos.OrgAWriteReason.T(r.Context()), http.StatusUnprocessableEntity
		}
		s.render(w, r, status, vadmin.AdminSuspendPage(vm))
		return
	}
	ctx := context.WithoutCancel(r.Context()) // cerrar la pestaña no deja el lote a medias
	done := 0
	var left, failed []string
	for _, h := range handles {
		if _, err := s.accounts.Suspend(ctx, c, h, reason); err != nil {
			msg := textos.OrgAOurFaultLog.T(ctx)
			if isUserFacing(err) {
				msg = accounts.Mensaje(ctx, err)
			} else {
				slog.ErrorContext(ctx, "administración: no se pudo suspender", "cuenta", h, "error", err)
			}
			left, failed = append(left, h), append(failed, "@"+h+": "+msg)
			continue
		}
		done++
	}
	ok := textos.OrgASuspendedCount.T(ctx, strconv.Itoa(done))
	if len(failed) > 0 {
		// En la misma página y no en el aviso flotante, que recorta: quedan solo las que fallaron, para repetirlas.
		vm := vadmin.AdminSuspendVM{Page: s.adminPage(w, r, u, textos.OrgASuspendTitle.T(r.Context()), textos.OrgAAccounts.T(r.Context())), Handles: left, Reason: reason, Return: back,
			Error: ok + " " + textos.OrgANotSuspended.T(ctx) + " " + strings.Join(failed, " · ")}
		s.render(w, r, http.StatusUnprocessableEntity, vadmin.AdminSuspendPage(vm))
		return
	}
	s.finish(w, r, back, nil, ok)
}
