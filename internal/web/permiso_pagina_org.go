package web

import "jighub/internal/authz"

func init() {
	machinePermLabel[string(authz.OrgProfile)] = "página de organizaciones"
}
