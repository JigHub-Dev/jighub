package authz

// ProjectImage: poner o quitar la imagen de un proyecto por la API, jh o MCP, y copiar la de una plantilla al crear un
// proyecto; en la web es cosa de una persona que mantiene el proyecto. Es de TokenMarked: un token lo lleva solo si la persona
// lo marca, y a un agente además tiene que poder hoy quien responde por él (marcados.go).
const ProjectImage Action = "project.image"

func init() {
	rule := projectMin[ProjectSettings] // quien mantiene
	rule.humanOnly = true               // una persona, o un agente con la marca
	projectMin[ProjectImage] = rule
	TerminalOnly, TokenMarked = append(TerminalOnly, ProjectImage), append(TokenMarked, ProjectImage)
}
