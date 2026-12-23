package web

import "jighub/internal/audit"

func init() {
	auditLabels[audit.TokenUsageDeleted] = "Borró gasto de tokens que había enviado"
	auditLabels[audit.TokenUsageBadgeOn] = "Encendió la imagen pública del gasto de tokens"
	auditLabels[audit.TokenUsageBadgeOff] = "Apagó la imagen pública del gasto de tokens"
}
