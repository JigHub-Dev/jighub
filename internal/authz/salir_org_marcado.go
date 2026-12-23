package authz

// OrgLeave: salir de una organización por la API, jh o MCP; en la web cada quien sale sin más. Se marca aparte porque para
// volver hace falta otra invitación. Solo lo usa una persona: la API rechaza a un agente, y a un dueño (cambiar quién es
// dueño se hace en la web).
const OrgLeave Action = "org.leave"

func init() {
	rule := orgMin[OrgRead]
	rule.humanOnly = true
	orgMin[OrgLeave] = rule
	TerminalOnly, TokenMarked = append(TerminalOnly, OrgLeave), append(TokenMarked, OrgLeave)
}
