package audit

// Lo que se cambia en los hitos y las etiquetas de un proyecto por la API (docs/API.md). El evento dice quién fue: con un
// token de agente, el agente.
const (
	MilestoneCreated   = "milestone.created"
	MilestoneChanged   = "milestone.changed" // editar, cerrar o reabrir
	MilestoneReordered = "milestone.reordered"
	MilestoneDeleted   = "milestone.deleted"
	LabelCreated       = "label.created"
	LabelChanged       = "label.changed"
	LabelDeleted       = "label.deleted"
	LabelDefaultsAdded = "label.defaults_added"
)
