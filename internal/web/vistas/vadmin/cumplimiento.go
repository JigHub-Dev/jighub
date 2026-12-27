package vadmin

import (
	"context"
	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
	"strconv"
	"strings"
)

// OrgComplianceVM es la página del resumen.
type OrgComplianceVM struct {
	vbase.OrgVM
	Summary accounts.ComplianceSummary
}

func complianceReason(ctx context.Context, a accounts.ComplianceAgent) string {
	switch a.Reason {
	case accounts.AgentResponsibleDisabled:
		return textos.OrgCResponsableApagado.T(ctx, a.Responsible)
	case accounts.AgentResponsibleOutside:
		return textos.OrgCResponsableFuera.T(ctx, a.Responsible)
	}
	return textos.OrgCSinResponsable.T(ctx)
}

func complianceAccessTitle(ctx context.Context, x accounts.ComplianceAccess) string {
	switch {
	case x.Kind == accounts.ComplianceAccessApp:
		return textos.OrgCAplicacionX.T(ctx, x.Name)
	case x.Name != "":
		return textos.OrgCCuentaTokenX.T(ctx, x.Account, x.Name)
	}
	return "@" + x.Account
}

func complianceAccessDetail(ctx context.Context, x accounts.ComplianceAccess) string {
	var what []string
	if x.Name == "" && x.Tokens > 0 {
		what = append(what, "tokens: "+strconv.Itoa(x.Tokens))
	}
	if x.Name == "" && x.Apps > 0 {
		what = append(what, textos.OrgCNAplicaciones.T(ctx, x.Apps))
	}
	perms := make([]string, len(x.Permissions))
	for i, p := range x.Permissions {
		perms[i] = authz.ActionLabelIn(ctx, authz.Action(p))
	}
	what = append(what, strings.Join(perms, ", "))
	return strings.Join(what, " · ")
}
