package vcuentas

// Pasos de la invitación para quien no tiene cuenta: las que no son de la administración piden antes demostrar el correo.
const (
	InviteStepEmail   = "correo"
	InviteStepCode    = "codigo"
	InviteStepAccount = "cuenta"

	InviteCodeCookie = "jighub_codigo_invitacion"
)
