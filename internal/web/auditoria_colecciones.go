package web

import (
	"jighub/internal/audit"
	"jighub/internal/idioma"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
)

func init() {
	vbase.AuditLabels[audit.CollectionCreated] = textos.ComunidadPortalAuditColeccionCreada.En(idioma.ES)
	vbase.AuditLabels[audit.CollectionUpdated] = textos.ComunidadPortalAuditColeccionCambiada.En(idioma.ES)
	vbase.AuditLabels[audit.CollectionDeleted] = textos.ComunidadPortalAuditColeccionBorrada.En(idioma.ES)
}
