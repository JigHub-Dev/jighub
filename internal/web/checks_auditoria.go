package web

import (
	"jighub/internal/audit"
	"jighub/internal/web/vistas/vbase"
)

// Cómo se lee en la auditoría el check que reporta un agente (api/checks_auditoria.go).
func init() {
	vbase.AuditLabels[audit.CheckReported] = "Reportó un check sobre un cambio"
}
