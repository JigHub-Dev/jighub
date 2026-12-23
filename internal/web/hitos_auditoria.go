package web

import "jighub/internal/audit"

func init() {
	auditLabels[audit.MilestoneCreated] = "Creó un hito"
	auditLabels[audit.MilestoneChanged] = "Cambió un hito"
	auditLabels[audit.MilestoneReordered] = "Cambió el orden de un hito"
	auditLabels[audit.MilestoneDeleted] = "Borró un hito"
	auditLabels[audit.LabelCreated] = "Creó una etiqueta"
	auditLabels[audit.LabelChanged] = "Cambió una etiqueta"
	auditLabels[audit.LabelDeleted] = "Borró una etiqueta"
	auditLabels[audit.LabelDefaultsAdded] = "Añadió las etiquetas de la organización"
}
