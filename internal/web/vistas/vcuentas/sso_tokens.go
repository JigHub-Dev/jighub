package vcuentas

import (
	"github.com/google/uuid"
	"jighub/internal/store"
	"jighub/internal/web/vistas/vbase"
	"time"
)

// SSOTokensVM es la lista de credenciales por organización.
type SSOTokensVM struct {
	vbase.Page
	One  bool // la pantalla de una sola organización
	Orgs []SSOTokenOrg
}

// SSOTokenOrg es una organización que exige SSO, con las credenciales de la persona.
type SSOTokenOrg struct {
	Org    store.Organization
	Active bool // la sesión del navegador es, ahora, una sesión SSO de la organización
	// Narrowed: la sesión nació de su SSO. Solo ve lo ya autorizado aquí y no autoriza nada más.
	Narrowed bool
	Rows     []SSOTokenRow
}

// SSOTokenRow es una credencial: un token, una aplicación o una sesión de terminal o de jig.
type SSOTokenRow struct {
	ID         uuid.UUID
	IsGrant    bool
	Name       string
	Detail     string
	Agent      string // del agente personal que la lleva; vacío si es de la persona
	Authorized time.Time
}
