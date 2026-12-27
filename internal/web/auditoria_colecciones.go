package web

import (
	"jighub/internal/audit"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
)

func init() {
	vbase.AuditText(audit.CollectionCreated, textos.ComunidadPortalAuditColeccionCreada)
	vbase.AuditText(audit.CollectionUpdated, textos.ComunidadPortalAuditColeccionCambiada)
	vbase.AuditText(audit.CollectionDeleted, textos.ComunidadPortalAuditColeccionBorrada)
}
