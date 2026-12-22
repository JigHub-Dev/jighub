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
)

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, _ *http.ServeMux) {
		g.HandleFunc("POST /admin/cuentas/suspender", s.adminOnly(s.fresh(s.adminSuspendMany)))
	})
}

// AdminSuspendVM es la página de confirmación.
type AdminSuspendVM struct {
	Page
	Handles []string
	Reason  string
	Error   string
	Return  string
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
		s.finish(w, r, back, errString("Marca al menos una cuenta."), "")
		return
	}
	if len(handles) > accounts.AdminPageSize {
		s.finish(w, r, back, errString("Se suspenden hasta "+strconv.Itoa(accounts.AdminPageSize)+" cuentas a la vez."), "")
		return
	}
	reason := formVal(r, "motivo")
	if formVal(r, "confirmar") != "si" || reason == "" {
		vm := AdminSuspendVM{Page: s.adminPage(w, r, u, "Suspender cuentas", "Cuentas"), Handles: handles, Return: back}
		status := http.StatusOK
		if formVal(r, "confirmar") == "si" {
			vm.Error, status = "Escribe el motivo.", http.StatusUnprocessableEntity
		}
		s.render(w, r, status, adminSuspendPage(vm))
		return
	}
	ctx := context.WithoutCancel(r.Context()) // cerrar la pestaña no deja el lote a medias
	done := 0
	var left, failed []string
	for _, h := range handles {
		if _, err := s.accounts.Suspend(ctx, c, h, reason); err != nil {
			msg := "fallo nuestro, mira el registro"
			if isUserFacing(err) {
				msg = err.Error()
			} else {
				slog.ErrorContext(ctx, "administración: no se pudo suspender", "cuenta", h, "error", err)
			}
			left, failed = append(left, h), append(failed, "@"+h+": "+msg)
			continue
		}
		done++
	}
	ok := "Cuentas suspendidas: " + strconv.Itoa(done) + "."
	if len(failed) > 0 {
		// En la misma página y no en el aviso flotante, que recorta: quedan solo las que fallaron, para repetirlas.
		vm := AdminSuspendVM{Page: s.adminPage(w, r, u, "Suspender cuentas", "Cuentas"), Handles: left, Reason: reason, Return: back,
			Error: ok + " Sin suspender o a medias: " + strings.Join(failed, " · ")}
		s.render(w, r, http.StatusUnprocessableEntity, adminSuspendPage(vm))
		return
	}
	s.finish(w, r, back, nil, ok)
}
