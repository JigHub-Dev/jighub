package web

import (
	"jighub/internal/audit"
	"jighub/internal/web/vistas/vbase"
)

func init() {
	vbase.AuditLabels[audit.CollectionCreated] = "Creó una colección"
	vbase.AuditLabels[audit.CollectionUpdated] = "Cambió una colección"
	vbase.AuditLabels[audit.CollectionDeleted] = "Borró una colección"
}
