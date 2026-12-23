package web

import (
	"jighub/internal/audit"
	"jighub/internal/web/vistas/vbase"
)

func init() {
	vbase.AuditLabels[audit.ReactionAdded] = "Puso una reacción"
	vbase.AuditLabels[audit.ReactionRemoved] = "Quitó una reacción"
}
