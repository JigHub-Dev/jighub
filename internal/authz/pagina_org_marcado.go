package authz

// OrgProfile: lo que la organización enseña de sí misma (nombre visible, descripción, imagen, sitio, enlaces y
// presentación) por la API, jh o MCP. En la web es OrgSettings, que ningún token lleva; este permiso cubre solo eso, se marca
// aparte y del agente pide además que quien responde por él sea dueño hoy (marcados.go). El nombre corto no entra.
const OrgProfile Action = "org.profile"

func init() {
	orgMin[OrgProfile] = orgMin[OrgSettings]
	TerminalOnly, TokenMarked = append(TerminalOnly, OrgProfile), append(TokenMarked, OrgProfile)
}
