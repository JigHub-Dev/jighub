package audit

// Acciones de issues que cruzan proyectos.
const (
	// IssueTransferred registra la transferencia de un issue a otro proyecto de la misma organización. ResourceID es
	// `org/proyecto#N` del origen; el detalle lleva el destino.
	IssueTransferred = "issue.transferred"
	// ChangeMarkRefused: entró un cambio con la marca de una unión que no es el suyo, y no cerró nada. ResourceID es
	// `org/proyecto@N`; el detalle lleva la propuesta, el agente de jig y por qué.
	ChangeMarkRefused = "change.mark.refused"
)
