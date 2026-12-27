package web

import (
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
)

func init() {
	machinePermLabel[string(authz.OrgIssueTypes)] = "tipos de issue"
	vbase.AuditText(audit.IssueTypeCreated, textos.CuentasRegistroAudIssueTypeCreated)
	vbase.AuditText(audit.IssueTypeUpdated, textos.CuentasRegistroAudIssueTypeUpdated)
	vbase.AuditText(audit.IssueTypeDeleted, textos.CuentasRegistroAudIssueTypeDeleted)
}
