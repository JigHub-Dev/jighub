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
)

func init() {
	auditLabels[audit.OrgDutyGranted] = "Dio un cargo en la organización"
	auditLabels[audit.OrgDutyRemoved] = "Quitó un cargo en la organización"
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, _ *http.ServeMux) {
		g.HandleFunc("GET /orgs/{org}/cargos", s.acct(s.orgDutiesPage))
		g.HandleFunc("POST /orgs/{org}/cargos", s.acct(s.fresh(s.orgDutiesSave)))
	})
}

// OrgDutiesVM es la pantalla de cargos.
type OrgDutiesVM struct {
	OrgVM
	CanEdit bool
	Rows    []store.ListOrgDutiesRow
	Mine    []string // los cargos de quien mira
}

func dutyLabel(duty string) string {
	if duty == authz.DutyBilling {
		return "Facturación"
	}
	return "Seguridad"
}

func dutyHelp(duty string) string {
	if duty == authz.DutyBilling {
		return "Ve y cambia el plan y la facturación."
	}
	return "Lee el resumen de seguridad, la auditoría y quién puede qué. No cambia nada."
}

// dutyLinks son las pantallas que abre un cargo.
func dutyLinks(slug, duty string) [][2]string {
	base := "/orgs/" + slug
	if duty == authz.DutyBilling {
		return [][2]string{{"Plan y facturación", base + "/facturacion"}}
	}
	return [][2]string{{"Resumen de seguridad", base + "/seguridad/resumen"}, {"Auditoría", base + "/auditoria"}, {"Quién puede qué", base + "/accesos"}}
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
	vm := OrgDutiesVM{OrgVM: s.orgBase(w, r, u, c, org, role, "cargos", "Cargos"), Rows: rows,
		CanEdit: s.authz.Can(r.Context(), c.Actor, authz.OrgSettings, authz.OrgRes(org.ID))}
	for _, x := range rows {
		if x.UserID == u.ID && !slices.Contains(vm.Mine, x.Duty) {
			vm.Mine = append(vm.Mine, x.Duty)
		}
	}
	s.render(w, r, http.StatusOK, orgDutiesView(vm))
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
