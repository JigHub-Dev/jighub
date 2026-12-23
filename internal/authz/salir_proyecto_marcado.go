package authz

// ProjectLeave: quitarse el acceso que uno tiene a su nombre en un proyecto por la API, jh o MCP; en la web se hace sin más.
// Se marca aparte porque para volver tiene que darlo otra persona. Solo lo usa una persona: la API rechaza a un agente.
const ProjectLeave Action = "project.leave"

func init() {
	rule := projectMin[ProjectRead]
	rule.humanOnly, rule.needsUser = true, true
	projectMin[ProjectLeave] = rule
	TerminalOnly, TokenMarked = append(TerminalOnly, ProjectLeave), append(TokenMarked, ProjectLeave)
}
