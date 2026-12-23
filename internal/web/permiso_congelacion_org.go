package web

import "jighub/internal/authz"

func init() {
	machinePermLabel[string(authz.OrgFreeze)] = "congelaciones de toda la organización"
}
