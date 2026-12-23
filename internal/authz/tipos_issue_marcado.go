package authz

// OrgIssueTypes: crear, cambiar y borrar los tipos de issue de la organización por la API, jh o MCP. En la web es
// OrgSettings, que ningún token lleva; este permiso cubre solo eso, se marca aparte y del agente pide además que quien
// responde por él sea dueño hoy (marcados.go).
const OrgIssueTypes Action = "org.issue_types"

func init() {
	orgMin[OrgIssueTypes] = orgMin[OrgSettings]
	TerminalOnly, TokenMarked = append(TerminalOnly, OrgIssueTypes), append(TokenMarked, OrgIssueTypes)
}
