package web

import "jighub/internal/authz"

func init() {
	machinePermLabel[string(authz.ProjectSections)] = "secciones de proyectos"
}
