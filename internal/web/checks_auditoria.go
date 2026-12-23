package web

import "jighub/internal/audit"

// Cómo se lee en la auditoría el check que reporta un agente (api/checks_auditoria.go).
func init() {
	auditLabels[audit.CheckReported] = "Reportó un check sobre un cambio"
}
