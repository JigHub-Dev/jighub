package audit

// Pedir entrar en una organización; aceptar es el alta de siempre (miembro o invitación).
const (
	OrgAccessRequested = "org.access.requested"
	OrgAccessWithdrawn = "org.access.withdrawn"
	OrgAccessRejected  = "org.access.rejected"
)
