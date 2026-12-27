package web

import (
	"jighub/internal/audit"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
)

func init() {
	vbase.AuditText(audit.LinkAdded, textos.CuentasDatosAuditEnlazo)
	vbase.AuditText(audit.LinkRemoved, textos.CuentasDatosAuditQuitoEnlace)
}
