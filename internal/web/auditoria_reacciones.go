package web

import (
	"jighub/internal/audit"
	"jighub/internal/idioma"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
)

func init() {
	vbase.AuditLabels[audit.ReactionAdded] = textos.ComunidadPortalAuditReaccionPuesta.En(idioma.ES)
	vbase.AuditLabels[audit.ReactionRemoved] = textos.ComunidadPortalAuditReaccionQuitada.En(idioma.ES)
}
