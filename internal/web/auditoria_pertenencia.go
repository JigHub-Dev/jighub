package web

import (
	"jighub/internal/audit"
	"jighub/internal/idioma"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
)

func init() {
	vbase.AuditLabels[audit.TeamLeft] = textos.OrgBAuditQuitaronEquipo.En(idioma.ES)
	vbase.AuditLabels[audit.OrgRemoved] = textos.OrgBAuditSacaronOrg.En(idioma.ES)
}
