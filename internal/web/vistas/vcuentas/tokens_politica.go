package vcuentas

import (
	"jighub/internal/tokens"
	"jighub/internal/web/vistas/vbase"
	"strings"
)

// agentTokenResponsible dice de quién es el agente sin nombrar otra organización.
func agentTokenResponsible(t tokens.OrgAgentToken, org string) string {
	out := "responsable: otra organización"
	if t.Own {
		out = "responsable: " + org
	}
	if t.Issuer != "" {
		out += " · emitido por @" + t.Issuer
	}
	return out
}

// agentTokenWhy dice qué no se comprobó.
func agentTokenWhy(t tokens.OrgAgentToken) string {
	var why []string
	switch {
	case t.BeforeSSO && t.BeforeStrongAuth:
		why = append(why, "Emitido sin comprobar el SSO ni los dos pasos.")
	case t.BeforeSSO:
		why = append(why, "Emitido sin comprobar el SSO.")
	case t.BeforeStrongAuth:
		why = append(why, "Emitido sin comprobar los dos pasos.")
	}
	if t.IssuerWithoutFactor {
		why = append(why, "Quien lo emitió no tiene dos pasos ni passkey.")
	}
	return strings.Join(why, " ")
}

// agentTokenButton es el nombre del botón de una fila: un agente puede tener varios tokens.
func agentTokenButton(t tokens.OrgAgentToken) string {
	what := "el token"
	if t.Session {
		what = "la sesión"
	}
	if t.CI {
		what = "la política de CI"
	}
	which := what + " del " + vbase.Fecha(t.Created)
	if t.Name != "" {
		which = what + " «" + t.Name + "»"
	}
	return "Quitar el acceso a " + which + " de @" + t.Agent
}
