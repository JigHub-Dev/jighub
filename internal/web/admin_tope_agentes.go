package web

// «Agentes» de una cuenta en la administración: cuántos tiene activos y subirle el tope, con un paso de confirmación.

import (
	"net/http"
	"strconv"

	"jighub/internal/accounts"
	"jighub/internal/store"
)

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, p *http.ServeMux) {
		g.HandleFunc("GET /admin/cuentas/{handle}/agentes", s.adminOnly(s.adminAgentLimit))
		g.HandleFunc("POST /admin/cuentas/{handle}/agentes", s.adminOnly(s.fresh(s.adminAgentLimitSet)))
	})
}

// AdminAgentLimitVM es la página. Confirm no vacío: se está confirmando ese cambio.
type AdminAgentLimitVM struct {
	Page
	Handle              string
	Active, Base, Limit int // Base 0: la instalación no tiene tope
	Granted             bool
	Error               string
	Value               string
	Confirm             string // la frase del cambio que se va a hacer
	ConfirmN            string // "0": volver al de la instalación
}

func (s *Server) adminAgentLimitVM(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) (AdminAgentLimitVM, int, bool) {
	who, active, grant, err := s.accounts.AdminAgentLimit(r.Context(), c, r.PathValue("handle"))
	if err != nil {
		s.adminFail(w, r, err)
		return AdminAgentLimitVM{}, 0, false
	}
	base := s.accounts.AgentsPerPerson
	return AdminAgentLimitVM{Page: s.adminPage(w, r, u, "Agentes de @"+who.Handle, "Agentes"), Handle: who.Handle,
		Active: active, Base: base, Limit: max(grant, base), Granted: grant > 0}, grant, true
}

func (s *Server) adminAgentLimit(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	vm, _, ok := s.adminAgentLimitVM(w, r, u, c)
	if !ok {
		return
	}
	s.render(w, r, http.StatusOK, adminAgentLimitPage(vm))
}

func (s *Server) adminAgentLimitSet(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	if !s.formOrFail(w, r) {
		return
	}
	vm, grant, ok := s.adminAgentLimitVM(w, r, u, c)
	if !ok {
		return
	}
	raw := formVal(r, "tope")
	n, err := strconv.Atoi(raw)
	if err != nil || n < 0 {
		vm.Value, vm.Error = raw, "Escribe el tope, un número entero."
		s.render(w, r, http.StatusUnprocessableEntity, adminAgentLimitPage(vm))
		return
	}
	if err := accounts.CheckAgentLimit(vm.Base, grant, n); err != nil {
		vm.Value, vm.Error = raw, err.Error()
		s.render(w, r, http.StatusUnprocessableEntity, adminAgentLimitPage(vm))
		return
	}
	if formVal(r, "confirmar") != "si" {
		vm.ConfirmN = raw
		to := n
		if n == 0 {
			to = vm.Base
		}
		vm.Confirm = "@" + vm.Handle + " pasa de un tope de " + strconv.Itoa(vm.Limit) + " agentes a " + strconv.Itoa(to) + ". Ahora tiene " + strconv.Itoa(vm.Active) + " activos."
		s.render(w, r, http.StatusOK, adminAgentLimitPage(vm))
		return
	}
	_, err = s.accounts.AdminSetAgentLimit(r.Context(), c, vm.Handle, n)
	s.finish(w, r, "/admin/cuentas/"+vm.Handle+"/agentes", err, "Tope de @"+vm.Handle+" cambiado.")
}
