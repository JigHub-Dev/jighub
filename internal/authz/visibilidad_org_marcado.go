package authz

// OrgVisibility: hacer pública o privada la organización por la API, jh o MCP. En la web es OrgSettings, que ningún token
// lleva; este permiso cubre solo eso, se marca aparte y del agente pide además que quien responde por él sea dueño hoy.
const OrgVisibility Action = "org.visibility"

func init() {
	orgMin[OrgVisibility] = orgMin[OrgSettings]
	TerminalOnly, TokenMarked = append(TerminalOnly, OrgVisibility), append(TokenMarked, OrgVisibility)
}
