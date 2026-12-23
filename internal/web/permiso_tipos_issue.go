package web

import (
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/web/vistas/vbase"
)

func init() {
	machinePermLabel[string(authz.OrgIssueTypes)] = "tipos de issue"
	vbase.AuditLabels[audit.IssueTypeCreated] = "Creó un tipo de issue"
	vbase.AuditLabels[audit.IssueTypeUpdated] = "Cambió un tipo de issue"
	vbase.AuditLabels[audit.IssueTypeDeleted] = "Borró un tipo de issue"
}
