package web

import (
	"jighub/internal/audit"
	"jighub/internal/idioma"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
)

func init() {
	vbase.AuditLabels[audit.LinkAdded] = textos.CuentasDatosAuditEnlazo.En(idioma.ES)
	vbase.AuditLabels[audit.LinkRemoved] = textos.CuentasDatosAuditQuitoEnlace.En(idioma.ES)
}
