package web

import "jighub/internal/authz"

func init() {
	machinePermLabel[string(authz.InstanceManage)] = "administrar la instalación"
}
