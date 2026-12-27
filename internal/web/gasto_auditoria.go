package web

import (
	"jighub/internal/audit"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
)

func init() {
	vbase.AuditText(audit.TokenUsageDeleted, textos.EnjambreParteAudBorroGasto)
	vbase.AuditText(audit.TokenUsageBadgeOn, textos.EnjambreParteAudImagenSi)
	vbase.AuditText(audit.TokenUsageBadgeOff, textos.EnjambreParteAudImagenNo)
}
