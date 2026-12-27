package vcuentas

import (
	"context"

	"jighub/internal/accounts"
	"jighub/internal/textos"
)

// ssoRuleText dice qué da una regla.
func ssoRuleText(ctx context.Context, r accounts.SSOGroupRule) string {
	out := ""
	if r.Role != "" {
		out = textos.CuentasEmpresaSSORolDe.T(ctx, roleName(ctx, r.Role))
	}
	if r.Team != "" {
		if out != "" {
			out += " " + textos.CuentasEmpresaSSOY.T(ctx) + " "
		}
		out += textos.CuentasEmpresaSSOEquipoRegla.T(ctx, r.TeamName)
	}
	return out
}
