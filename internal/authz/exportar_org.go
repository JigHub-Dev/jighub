package authz

// OrgExport: descargar los datos de la organización (miembros, equipos, accesos, tableros…). Es de sus dueños; en un token
// solo va marcado, y un agente además necesita que quien responde por él sea dueño (marcados.go).
const OrgExport Action = "org.export"

func init() {
	orgMin[OrgExport] = orgMin[OrgMembersManage]
	TerminalOnly, TokenMarked = append(TerminalOnly, OrgExport), append(TokenMarked, OrgExport)
}
