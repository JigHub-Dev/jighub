package audit

import "github.com/google/uuid"

// TrunkSettings es la línea de cambiar los ajustes de troncos de un proyecto, la misma desde la web y desde la API. Falta
// firmarla con By.
func TrunkSettings(org, project uuid.UUID, ip string, perOwner int) Event {
	return Event{OrgID: &org, Action: ProjectUpdated, ResourceKind: "project", ResourceID: project.String(), IP: ip,
		Detail: map[string]any{"troncos_por_responsable": perOwner}}
}
