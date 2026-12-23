package web

import "jighub/internal/authz"

func init() {
	machinePermLabel[string(authz.ProjectLeave)] = "salir de proyectos"
}
