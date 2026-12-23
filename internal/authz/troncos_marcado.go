package authz

// ProjectTrunks: crear, cerrar y ajustar troncos por la API, jh o MCP. Antes iba colgado de project.land y
// project.settings, que un token ya podía llevar para otra cosa: es permiso aparte, que se marca, y ningún token anterior lo
// tiene. No da nada solo: hace falta además el permiso de siempre y el mismo rol. La web no lo mira.
const ProjectTrunks Action = "project.trunks"

func init() {
	projectMin[ProjectTrunks] = projectMin[ProjectLand]
	TerminalOnly, TokenMarked = append(TerminalOnly, ProjectTrunks), append(TokenMarked, ProjectTrunks)
}
