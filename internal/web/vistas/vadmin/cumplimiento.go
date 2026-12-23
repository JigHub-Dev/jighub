package vadmin

import (
	"jighub/internal/accounts"
	"jighub/internal/web/vistas/vbase"
	"strconv"
	"strings"
)

// OrgComplianceVM es la página del resumen.
type OrgComplianceVM struct {
	vbase.OrgVM
	Summary accounts.ComplianceSummary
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
