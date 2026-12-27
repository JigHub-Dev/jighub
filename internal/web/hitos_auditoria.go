package web

import (
	"jighub/internal/audit"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
)

func init() {
	vbase.AuditText(audit.MilestoneCreated, textos.CuentasRegistroAudMilestoneCreated)
	vbase.AuditText(audit.MilestoneChanged, textos.CuentasRegistroAudMilestoneChanged)
	vbase.AuditText(audit.MilestoneReordered, textos.CuentasRegistroAudMilestoneReordered)
	vbase.AuditText(audit.MilestoneDeleted, textos.CuentasRegistroAudMilestoneDeleted)
	vbase.AuditText(audit.LabelCreated, textos.CuentasRegistroAudLabelCreated)
	vbase.AuditText(audit.LabelChanged, textos.CuentasRegistroAudLabelChanged)
	vbase.AuditText(audit.LabelDeleted, textos.CuentasRegistroAudLabelDeleted)
	vbase.AuditText(audit.LabelDefaultsAdded, textos.CuentasRegistroAudLabelDefaultsAdded)
}
