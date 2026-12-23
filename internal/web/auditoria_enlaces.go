package web

import "jighub/internal/audit"

func init() {
	auditLabels[audit.LinkAdded] = "Enlazó un cambio o un issue"
	auditLabels[audit.LinkRemoved] = "Quitó un enlace de un cambio o un issue"
}
