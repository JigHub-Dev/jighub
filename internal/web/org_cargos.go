package web

// Cargos de una organización (/orgs/{org}/cargos): los ve quien es de ella; los da y los quita un dueño, confirmando que es
// él (accounts/org_cargos.go).

import (
	"net/http"
	"slices"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/store"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcuentas"
)

func init() {
	vbase.AuditLabels[audit.OrgDutyGranted] = "Dio un cargo en la organización"
	vbase.AuditLabels[audit.OrgDutyRemoved] = "Quitó un cargo en la organización"
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, _ *http.ServeMux) {
		g.HandleFunc("GET /orgs/{org}/cargos", s.acct(s.orgDutiesPage))
		g.HandleFunc("POST /orgs/{org}/cargos", s.acct(s.fresh(s.orgDutiesSave)))
	})
}

func (s *Server) orgDutiesPage(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	org, role, ok := s.loadOrg(w, r, c)
	if !ok {
		return
	}
	if role == authz.RoleNone {
		s.notFound(w, r)
		return
	}
	rows, err := s.q.ListOrgDuties(r.Context(), org.ID)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer los cargos", "Es un fallo nuestro; mira el registro del servidor.")
		return
	}
	vm := vcuentas.OrgDutiesVM{OrgVM: s.orgBase(w, r, u, c, org, role, "cargos", "Cargos"), Rows: rows,
		CanEdit: s.authz.Can(r.Context(), c.Actor, authz.OrgSettings, authz.OrgRes(org.ID))}
	for _, x := range rows {
		if x.UserID == u.ID && !slices.Contains(vm.Mine, x.Duty) {
			vm.Mine = append(vm.Mine, x.Duty)
		}
	}
	s.render(w, r, http.StatusOK, vcuentas.OrgDutiesView(vm))
}

func (s *Server) orgDutiesSave(w http.ResponseWriter, r *http.Request, _ store.User, c accounts.Caller) {
	org, _, ok := s.loadOrg(w, r, c)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	on := formVal(r, "accion") != "quitar"
	msg := "Cargo dado."
	if !on {
		msg = "Cargo quitado."
	}
	err := s.accounts.SetOrgDuty(r.Context(), c, org, formVal(r, "cuenta"), formVal(r, "cargo"), on)
	s.finish(w, r, "/orgs/"+org.Slug+"/cargos", err, msg)
}
