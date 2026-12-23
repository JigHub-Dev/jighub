package web

import (
	"jighub/internal/audit"
	"jighub/internal/web/vistas/vbase"
)

func init() {
	vbase.AuditLabels[audit.MarkersProtected] = "Cambió los marcadores protegidos"
	vbase.AuditLabels[audit.MarkerRefused] = "Se le negó tocar un marcador protegido"
}
