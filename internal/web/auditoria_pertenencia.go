package web

import (
	"jighub/internal/audit"
	"jighub/internal/web/vistas/vbase"
)

func init() {
	vbase.AuditLabels[audit.TeamLeft] = "Te quitaron de un equipo"
	vbase.AuditLabels[audit.OrgRemoved] = "Te sacaron de una organización"
}
