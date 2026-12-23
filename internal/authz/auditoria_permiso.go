package authz

// OrgAudit también lo lleva un token, solo si la persona lo marca: leer la auditoría no da poder, y con ella un agente de
// confianza vigila la organización. Sigue pidiendo ser dueño (o que lo sea quien responde por el agente). Los destinos del
// envío continuo y las reglas de seguridad son de una persona.
func init() {
	TerminalOnly = append(TerminalOnly, OrgAudit)
	TokenMarked = append(TokenMarked, OrgAudit)
}
