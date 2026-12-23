package vcuentas

import (
	"jighub/internal/store"
	"jighub/internal/web/vistas/vbase"
)

// JoinAskVM es la pantalla de quien entró por SSO en una organización de la que no es: entrar no acepta nada.
type JoinAskVM struct {
	vbase.AuthPage
	Org store.Organization
	// Invite es lo que puede aceptar; nil si rechazó una hace poco.
	Invite *store.OrgMemberInvite
	// Mine: la sesión abierta es la de la cuenta invitada y el botón acepta aquí mismo. Other es otra cuenta con sesión.
	Mine  bool
	Other string
	// Handle es la cuenta invitada y Contact, a quién escribir: quien solo entraba por SSO pide el acceso a la administración.
	Handle, Contact string
}
