package vcuentas

import (
	"context"
	"jighub/internal/accounts"
	"jighub/internal/store"
	"jighub/internal/textos"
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
	Seguir     string // adónde iba quien activó el factor porque una organización lo exige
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
	// EnterpriseClosed, si no está vacío, es por qué quien mira no puede configurar el SSO ni SCIM: se dice en vez de enlazarlos.
	EnterpriseClosed string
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

func agentesFuera(ctx context.Context, n int) string {
	return textos.CuentasEntrarAgentesFuera.T(ctx, n)
}
