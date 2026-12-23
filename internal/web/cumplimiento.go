package web

// «Resumen de seguridad» de una organización (internal/accounts/cumplimiento.go).

import (
	"log/slog"
	"net/http"
	"strconv"
	"strings"

	"jighub/internal/accounts"
	"jighub/internal/store"
)

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, p *http.ServeMux) {
		g.HandleFunc("GET /orgs/{org}/seguridad/resumen", s.acct(s.orgCompliancePage))
	})
}

// OrgComplianceVM es la página del resumen.
type OrgComplianceVM struct {
	OrgVM
	Summary accounts.ComplianceSummary
}

func (s *Server) orgCompliancePage(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	org, role, ok := s.loadOrg(w, r, c)
	if !ok {
		return
	}
	rep, err := s.accounts.OrgCompliance(r.Context(), c, org)
	if err != nil {
		if accounts.KindOf(err) == accounts.KindForbidden {
			s.fail(w, r, http.StatusForbidden, "Solo para dueños", "El resumen de seguridad de una organización lo ven sus dueños.")
			return
		}
		slog.ErrorContext(r.Context(), "no se pudo armar el resumen de seguridad", "error", err)
		s.fail(w, r, http.StatusInternalServerError, "No pudimos armar el resumen", "Es un fallo nuestro; mira el registro del servidor.")
		return
	}
	noStore(w)
	s.render(w, r, http.StatusOK, orgCompliancePageView(OrgComplianceVM{OrgVM: s.orgBase(w, r, u, c, org, role, "seguridad", "Resumen de seguridad"), Summary: rep}))
}

func complianceReason(a accounts.ComplianceAgent) string {
	switch a.Reason {
	case accounts.AgentResponsibleDisabled:
		return "Su responsable, @" + a.Responsible + ", está desactivado."
	case accounts.AgentResponsibleOutside:
		return "Su responsable, @" + a.Responsible + ", ya no es de la organización."
	}
	return "No tiene responsable."
}

func complianceAccessTitle(x accounts.ComplianceAccess) string {
	switch {
	case x.Kind == accounts.ComplianceAccessApp:
		return "Aplicación " + x.Name
	case x.Name != "":
		return "@" + x.Account + ", token «" + x.Name + "»"
	}
	return "@" + x.Account
}

func complianceAccessDetail(x accounts.ComplianceAccess) string {
	var what []string
	if x.Name == "" && x.Tokens > 0 {
		what = append(what, "tokens: "+strconv.Itoa(x.Tokens))
	}
	if x.Name == "" && x.Apps > 0 {
		what = append(what, "aplicaciones: "+strconv.Itoa(x.Apps))
	}
	what = append(what, strings.Join(x.Permissions, ", "))
	return strings.Join(what, " · ")
}
