package vcuentas

import (
	"context"
	"strings"

	"jighub/internal/idioma"
	"jighub/internal/textos"
	"jighub/internal/tokens"
)

// agentTokenResponsible dice de quién es el agente sin nombrar otra organización.
func agentTokenResponsible(ctx context.Context, t tokens.OrgAgentToken, org string) string {
	out := textos.CuentasTokensRespOtra.T(ctx)
	if t.Own {
		out = textos.CuentasTokensRespOrg.T(ctx, org)
	}
	if t.Issuer != "" {
		out += " · " + textos.CuentasTokensEmitidoPor.T(ctx, t.Issuer)
	}
	return out
}

// agentTokenWhy dice qué no se comprobó.
func agentTokenWhy(ctx context.Context, t tokens.OrgAgentToken) string {
	var why []string
	switch {
	case t.BeforeSSO && t.BeforeStrongAuth:
		why = append(why, textos.CuentasTokensSinSSONiDos.T(ctx))
	case t.BeforeSSO:
		why = append(why, textos.CuentasTokensSinSSO.T(ctx))
	case t.BeforeStrongAuth:
		why = append(why, textos.CuentasTokensSinDosPasos.T(ctx))
	}
	if t.IssuerWithoutFactor {
		why = append(why, textos.CuentasTokensEmisorSinFactor.T(ctx))
	}
	return strings.Join(why, " ")
}

// agentTokenButton es el nombre del botón de una fila: un agente puede tener varios tokens.
func agentTokenButton(ctx context.Context, t tokens.OrgAgentToken) string {
	what := textos.CuentasTokensElToken.T(ctx)
	if t.Session {
		what = textos.CuentasTokensLaSesion.T(ctx)
	}
	if t.CI {
		what = textos.CuentasTokensLaPolitica.T(ctx)
	}
	day := "—"
	if !t.Created.IsZero() {
		day = idioma.Dia(ctx, t.Created.Local())
	}
	which := textos.CuentasTokensDelDia.T(ctx, what, day)
	if t.Name != "" {
		which = textos.CuentasTokensConNombre.T(ctx, what, t.Name)
	}
	return textos.CuentasTokensQuitarDe.T(ctx, which, t.Agent)
}
