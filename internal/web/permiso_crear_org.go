package web

import "jighub/internal/authz"

func init() {
	machinePermLabel[string(authz.OrgCreate)] = "crear organizaciones"
}
