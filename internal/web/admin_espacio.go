package web

// «Espacio» de una cuenta en la administración: ver cuánto ocupa y subirle el tope, con un paso de confirmación.

import (
	"net/http"
	"strconv"

	"jighub/internal/accounts"
	"jighub/internal/espacio"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vadmin"
)

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, p *http.ServeMux) {
		g.HandleFunc("GET /admin/cuentas/{handle}/espacio", s.adminOnly(s.adminStorage))
		g.HandleFunc("POST /admin/cuentas/{handle}/espacio", s.adminOnly(s.adminStorageSet))
	})
}

func (s *Server) adminStorageVM(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) (vadmin.AdminStorageVM, store.User, int64, int64, bool) {
	who, base, grant, err := s.accounts.AdminStorageLimit(r.Context(), c, r.PathValue("handle"))
	if err != nil {
		s.adminFail(w, r, err)
		return vadmin.AdminStorageVM{}, who, 0, 0, false
	}
	vm := vadmin.AdminStorageVM{Page: s.adminPage(w, r, u, textos.OrgAStorageOf.T(r.Context(), who.Handle), textos.OrgAStorage.T(r.Context())), Handle: who.Handle,
		Base: vadmin.AdminSize(r.Context(), base<<20), Limit: vadmin.AdminSize(r.Context(), max(grant, base)<<20), Granted: grant > 0, Unlimited: base <= 0}
	ov, err := s.space.Overview(r.Context(), espacio.Person(who.ID))
	if err != nil {
		s.logErr(r, err)
		vm.Used = textos.OrgAUnmeasuredShort.T(r.Context())
	} else {
		vm.Used = vadmin.AdminSize(r.Context(), ov.Used())
	}
	return vm, who, base, grant, true
}

func (s *Server) adminStorage(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	vm, _, _, _, ok := s.adminStorageVM(w, r, u, c)
	if !ok {
		return
	}
	s.render(w, r, http.StatusOK, vadmin.AdminStoragePage(vm))
}

func (s *Server) adminStorageSet(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	if !s.formOrFail(w, r) {
		return
	}
	vm, who, base, grant, ok := s.adminStorageVM(w, r, u, c)
	if !ok {
		return
	}
	raw := formVal(r, "gb")
	gb, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || gb < 0 || gb > accounts.MaxStorageLimitMB>>10 {
		vm.Value, vm.Error = raw, textos.OrgALimitGB.T(r.Context())
		s.render(w, r, http.StatusUnprocessableEntity, vadmin.AdminStoragePage(vm))
		return
	}
	mb := gb << 10
	if err := accounts.CheckStorageLimit(base, grant, mb); err != nil {
		vm.Value, vm.Error = raw, accounts.Mensaje(r.Context(), err)
		s.render(w, r, http.StatusUnprocessableEntity, vadmin.AdminStoragePage(vm))
		return
	}
	if formVal(r, "confirmar") != "si" {
		vm.ConfirmGB = raw
		to := mb
		if mb == 0 {
			to = base
		}
		vm.Confirm = textos.OrgALimitFromTo.T(r.Context(), who.Handle, vm.Limit, vadmin.AdminSize(r.Context(), to<<20)) + " " + textos.OrgANowUses.T(r.Context(), vm.Used)
		s.render(w, r, http.StatusOK, vadmin.AdminStoragePage(vm))
		return
	}
	done := textos.OrgALimitChanged.T(r.Context(), who.Handle)
	_, err = s.accounts.AdminSetStorageLimit(r.Context(), c, who.Handle, mb)
	s.finish(w, r, "/admin/cuentas/"+who.Handle+"/espacio", err, done)
}
