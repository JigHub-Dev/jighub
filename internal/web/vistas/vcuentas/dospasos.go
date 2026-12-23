package vcuentas

import (
	"jighub/internal/accounts"
	"jighub/internal/store"
	"jighub/internal/tokens"
	"jighub/internal/twofactor"
	"jighub/internal/web/vistas/vbase"
	"strings"
)

// DosPasosVM es la pantalla Ajustes → Dos pasos.
type DosPasosVM struct {
	vbase.Page
	Status     twofactor.Status
	Enrollment *twofactor.Enrollment // alta en curso
	Account    string                // nombre de la cuenta en la app
	Codes      []string              // códigos de recuperación recién generados: se muestran una sola vez
	CodesTitle string
	Passkeys   int
	PolicyOrgs []string // organizaciones que exigen un factor (impiden desactivarlo sin passkey)
	SoloAlta   bool     // sesión de SSO: activa el TOTP y no lo cambia (web/sso_alcance.go)
}

// SegundoFactorVM es la pantalla de entrada «Verificación en dos pasos».
type SegundoFactorVM struct {
	vbase.AuthPage
	Handle  string
	ViaText string
	Error   string
}

// StrongAuthWallVM es la pantalla que se ve en una organización que exige un factor que aún no se tiene.
type StrongAuthWallVM struct {
	vbase.Page
	Org        store.Organization
	CanTurnOff bool // es dueño: puede cambiar la política desde Seguridad
	SSO        bool // la sesión nació del SSO y no abre los ajustes de la cuenta
	SSOEnrol   bool // salvo el TOTP: a esta cuenta solo la abre ese SSO
}

// OrgSecurityVM es la pestaña Seguridad de la organización.
type OrgSecurityVM struct {
	vbase.OrgVM
	Report accounts.StrongAuthReport
	// Domain es la regla «solo miembros de tus dominios» (dominio_miembros.go).
	Domain accounts.MemberDomainStatus
	// AgentTokens son los tokens de agente que no cumplen; solo se miran con alguna política encendida.
	AgentTokens []tokens.OrgAgentToken
}

func claveAgrupada(secret string) string {
	var b strings.Builder
	for i, r := range secret {
		if i > 0 && i%4 == 0 {
			b.WriteByte(' ')
		}
		b.WriteRune(r)
	}
	return b.String()
}

func agentesFuera(n int) string {
	if n == 1 {
		return "1 agente de esas personas también queda fuera."
	}
	return vbase.ItoaN(n) + " agentes de esas personas también quedan fuera."
}

func pluralDP(n int) string {
	if n == 1 {
		return "código"
	}
	return "códigos"
}
