package authz

// Los webhooks de la organización van en el token personal, en la sesión de `jh` y, desde que se marca, en el token de un
// agente: a él además le hace falta que quien responde por él sea dueño hoy (marcados.go). Los ya dados no lo ganan.
func init() {
	TerminalOnly, TokenMarked = append(TerminalOnly, OrgWebhooks), append(TokenMarked, OrgWebhooks)
}
