package web

import "jighub/internal/audit"

func init() {
	auditLabels[audit.MarkersProtected] = "Cambió los marcadores protegidos"
	auditLabels[audit.MarkerRefused] = "Se le negó tocar un marcador protegido"
}
