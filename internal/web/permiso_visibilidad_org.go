package web

import "jighub/internal/authz"

func init() {
	machinePermLabel[string(authz.OrgVisibility)] = "visibilidad de la organización" // idioma: no (machinePerm la traduce)
}
