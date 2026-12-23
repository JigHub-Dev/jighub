package authz

// OrgSecurityRead: leer el resumen de cumplimiento (quién no tiene dos pasos, credenciales con mucho alcance, agentes sin
// responsable). Pide ser dueño, como la política de Seguridad, pero solo lee: un token lo lleva si la persona lo marca.
// Cambiar la política sigue siendo OrgSecurity, de una persona.
const OrgSecurityRead Action = "org.security.read"

func init() {
	orgMin[OrgSecurityRead] = orgMin[OrgSecurity]
	TerminalOnly = append(TerminalOnly, OrgSecurityRead)
	TokenMarked = append(TokenMarked, OrgSecurityRead)
}
