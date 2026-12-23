package web

import "jighub/internal/authz"

func init() {
	machinePermLabel[string(authz.OrgOutsideRemove)] = "quitar externos"
}
