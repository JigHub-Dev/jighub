package web

import (
	"jighub/internal/audit"
	"jighub/internal/web/vistas/vbase"
)

func init() {
	vbase.AuditLabels[audit.MilestoneCreated] = "Creó un hito"
	vbase.AuditLabels[audit.MilestoneChanged] = "Cambió un hito"
	vbase.AuditLabels[audit.MilestoneReordered] = "Cambió el orden de un hito"
	vbase.AuditLabels[audit.MilestoneDeleted] = "Borró un hito"
	vbase.AuditLabels[audit.LabelCreated] = "Creó una etiqueta"
	vbase.AuditLabels[audit.LabelChanged] = "Cambió una etiqueta"
	vbase.AuditLabels[audit.LabelDeleted] = "Borró una etiqueta"
	vbase.AuditLabels[audit.LabelDefaultsAdded] = "Añadió las etiquetas de la organización"
}
