package web

import "jighub/internal/authz"

func init() {
	machinePermLabel[string(authz.OrgVisibility)] = "visibilidad de la organización"
}
