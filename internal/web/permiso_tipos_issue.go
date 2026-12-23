package web

import (
	"jighub/internal/audit"
	"jighub/internal/authz"
)

func init() {
	machinePermLabel[string(authz.OrgIssueTypes)] = "tipos de issue"
	auditLabels[audit.IssueTypeCreated] = "Creó un tipo de issue"
	auditLabels[audit.IssueTypeUpdated] = "Cambió un tipo de issue"
	auditLabels[audit.IssueTypeDeleted] = "Borró un tipo de issue"
}
