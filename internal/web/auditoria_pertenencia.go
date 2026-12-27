package web

import (
	"jighub/internal/audit"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
)

func init() {
	vbase.AuditText(audit.TeamLeft, textos.OrgBAuditQuitaronEquipo)
	vbase.AuditText(audit.OrgRemoved, textos.OrgBAuditSacaronOrg)
}
