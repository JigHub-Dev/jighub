package authz

// ProjectSections es encender y apagar secciones para un agente (al editar un proyecto o al copiar ajustes): cambia lo que se ve del
// proyecto, así que se marca aparte y pide además que quien responde por él pueda (marcados.go). Las personas siguen con
// project.settings.
const ProjectSections Action = "project.sections"

func init() {
	rule := projectMin[ProjectSettings]
	rule.humanOnly = true
	projectMin[ProjectSections] = rule
	TerminalOnly, TokenMarked = append(TerminalOnly, ProjectSections), append(TokenMarked, ProjectSections)
}
