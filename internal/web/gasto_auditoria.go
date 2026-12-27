package web

import (
	"jighub/internal/audit"
	"jighub/internal/web/vistas/vbase"
)

func init() {
	vbase.AuditLabels[audit.TokenUsageDeleted] = "Borró gasto de tokens que había enviado"        // idioma: no (AuditLabels es de otra zona; traducción en textos)
	vbase.AuditLabels[audit.TokenUsageBadgeOn] = "Encendió la imagen pública del gasto de tokens" // idioma: no (AuditLabels es de otra zona; traducción en textos)
	vbase.AuditLabels[audit.TokenUsageBadgeOff] = "Apagó la imagen pública del gasto de tokens"   // idioma: no (AuditLabels es de otra zona; traducción en textos)
}
