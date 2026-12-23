package web

import (
	"jighub/internal/audit"
	"jighub/internal/web/vistas/vbase"
)

func init() {
	vbase.AuditLabels[audit.LinkAdded] = "Enlazó un cambio o un issue"
	vbase.AuditLabels[audit.LinkRemoved] = "Quitó un enlace de un cambio o un issue"
}
