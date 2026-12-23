package audit

// Líneas del registro de seguridad de quien pierde una pertenencia porque se la quitó otra persona. Son de la cuenta, sin
// organización, y de ellas sale su aviso (internal/notify/pertenencia.go).
const (
	TeamLeft   = "account.team.left"
	OrgRemoved = "account.org.removed"
	// MemberToOutside va en la auditoría de la organización: un miembro pasó a colaborador externo.
	MemberToOutside = "org.member.outside"
)
