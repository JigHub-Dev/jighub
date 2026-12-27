package web

import (
	"jighub/internal/audit"
	"jighub/internal/textos"
)

func init() {
	issuesImportarAudit(audit.MarkersProtected, textos.IssuesIEtqAudMarcadores)
	issuesImportarAudit(audit.MarkerRefused, textos.IssuesIEtqAudMarcadorNegado)
}
