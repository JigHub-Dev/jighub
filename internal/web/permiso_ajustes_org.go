package web

import "jighub/internal/authz"

func init() {
	machinePermLabel[string(authz.OrgDefaults)] = "ajustes de organización para sus proyectos" // idioma: no (machinePerm la traduce)
}
