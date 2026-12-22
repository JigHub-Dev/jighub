package web

// «Espacio» de una cuenta en la administración: ver cuánto ocupa y subirle el tope, con un paso de confirmación.

import (
	"net/http"
	"strconv"

	"jighub/internal/accounts"
	"jighub/internal/espacio"
	"jighub/internal/quota"
	"jighub/internal/store"
)

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, p *http.ServeMux) {
		g.HandleFunc("GET /admin/cuentas/{handle}/espacio", s.adminOnly(s.adminStorage))
		g.HandleFunc("POST /admin/cuentas/{handle}/espacio", s.adminOnly(s.fresh(s.adminStorageSet)))
	})
}

// AdminStorageVM es la página. Confirm no vacío: se está confirmando ese cambio.
type AdminStorageVM struct {
	Page
	Handle             string
	Used, Base, Limit  string
	Granted, Unlimited bool
	Error              string
	Value              string // lo escrito, en GB
	Confirm            string // la frase del cambio que se va a hacer
	ConfirmGB          string // "0": volver al de la instalación
}

func (s *Server) adminStorageVM(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) (AdminStorageVM, store.User, int64, int64, bool) {
	who, base, grant, err := s.accounts.AdminStorageLimit(r.Context(), c, r.PathValue("handle"))
	if err != nil {
		s.adminFail(w, r, err)
		return AdminStorageVM{}, who, 0, 0, false
	}
	vm := AdminStorageVM{Page: s.adminPage(w, r, u, "Espacio de @"+who.Handle, "Espacio"), Handle: who.Handle,
		Base: quota.Size(base << 20), Limit: quota.Size(max(grant, base) << 20), Granted: grant > 0, Unlimited: base <= 0}
	ov, err := s.space.Overview(r.Context(), espacio.Person(who.ID))
	if err != nil {
		s.logErr(r, err)
		vm.Used = "no se pudo medir"
	} else {
		vm.Used = quota.Size(ov.Used())
	}
	return vm, who, base, grant, true
}

func (s *Server) adminStorage(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	vm, _, _, _, ok := s.adminStorageVM(w, r, u, c)
	if !ok {
		return
	}
	s.render(w, r, http.StatusOK, adminStoragePage(vm))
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
		vm.Value, vm.Error = raw, "Escribe el tope en GB, un número entero."
		s.render(w, r, http.StatusUnprocessableEntity, adminStoragePage(vm))
		return
	}
	mb := gb << 10
	if err := accounts.CheckStorageLimit(base, grant, mb); err != nil {
		vm.Value, vm.Error = raw, err.Error()
		s.render(w, r, http.StatusUnprocessableEntity, adminStoragePage(vm))
		return
	}
	if formVal(r, "confirmar") != "si" {
		vm.ConfirmGB = raw
		to := mb
		if mb == 0 {
			to = base
		}
		vm.Confirm = "@" + who.Handle + " pasa de un tope de " + vm.Limit + " a " + quota.Size(to<<20) + ". Ahora ocupa " + vm.Used + "."
		s.render(w, r, http.StatusOK, adminStoragePage(vm))
		return
	}
	done := "Tope de @" + who.Handle + " cambiado."
	_, err = s.accounts.AdminSetStorageLimit(r.Context(), c, who.Handle, mb)
	s.finish(w, r, "/admin/cuentas/"+who.Handle+"/espacio", err, done)
}
