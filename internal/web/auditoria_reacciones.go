package web

import (
	"jighub/internal/audit"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
)

func init() {
	vbase.AuditText(audit.ReactionAdded, textos.ComunidadPortalAuditReaccionPuesta)
	vbase.AuditText(audit.ReactionRemoved, textos.ComunidadPortalAuditReaccionQuitada)
}
