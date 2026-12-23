package authz

// OrgCreate: crear una organización por la API, jh o MCP; en la web cada quien la crea sin más. Es de una persona: quien la
// crea queda como dueña, y un agente no gana eso. Si la instalación deja crearlas lo decide accounts.CreateOrg, como en la
// web. Es de TokenMarked: el token de una persona lo lleva solo si ella lo marca.
const OrgCreate Action = "org.create"

func init() {
	TerminalOnly, TokenMarked = append(TerminalOnly, OrgCreate), append(TokenMarked, OrgCreate)
}
