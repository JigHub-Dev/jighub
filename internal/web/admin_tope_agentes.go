package web

// «Agentes» de una cuenta en la administración: cuántos tiene activos y subirle el tope, con un paso de confirmación.

import (
	"net/http"
	"strconv"

	"jighub/internal/accounts"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vadmin"
)

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, p *http.ServeMux) {
		g.HandleFunc("GET /admin/cuentas/{handle}/agentes", s.adminOnly(s.adminAgentLimit))
		g.HandleFunc("POST /admin/cuentas/{handle}/agentes", s.adminOnly(s.adminAgentLimitSet))
	})
}

func (s *Server) adminAgentLimitVM(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) (vadmin.AdminAgentLimitVM, int, bool) {
	who, active, grant, err := s.accounts.AdminAgentLimit(r.Context(), c, r.PathValue("handle"))
	if err != nil {
		s.adminFail(w, r, err)
		return vadmin.AdminAgentLimitVM{}, 0, false
	}
	base := s.accounts.AgentsPerPerson
	return vadmin.AdminAgentLimitVM{Page: s.adminPage(w, r, u, textos.OrgAAgentsOf.T(r.Context(), who.Handle), textos.ComunAgentes.T(r.Context())), Handle: who.Handle,
		Active: active, Base: base, Limit: max(grant, base), Granted: grant > 0}, grant, true
}

func (s *Server) adminAgentLimit(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	vm, _, ok := s.adminAgentLimitVM(w, r, u, c)
	if !ok {
		return
	}
	s.render(w, r, http.StatusOK, vadmin.AdminAgentLimitPage(vm))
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
		vm.Value, vm.Error = raw, textos.OrgALimitNumber.T(r.Context())
		s.render(w, r, http.StatusUnprocessableEntity, vadmin.AdminAgentLimitPage(vm))
		return
	}
	if err := accounts.CheckAgentLimit(vm.Base, grant, n); err != nil {
		vm.Value, vm.Error = raw, accounts.Mensaje(r.Context(), err)
		s.render(w, r, http.StatusUnprocessableEntity, vadmin.AdminAgentLimitPage(vm))
		return
	}
	if formVal(r, "confirmar") != "si" {
		vm.ConfirmN = raw
		to := n
		if n == 0 {
			to = vm.Base
		}
		vm.Confirm = textos.OrgAAgentsFromTo.T(r.Context(), vm.Handle, vm.Limit, to) + " " + textos.OrgANowActive.T(r.Context(), vm.Active)
		s.render(w, r, http.StatusOK, vadmin.AdminAgentLimitPage(vm))
		return
	}
	_, err = s.accounts.AdminSetAgentLimit(r.Context(), c, vm.Handle, n)
	s.finish(w, r, "/admin/cuentas/"+vm.Handle+"/agentes", err, textos.OrgALimitChanged.T(r.Context(), vm.Handle))
}
