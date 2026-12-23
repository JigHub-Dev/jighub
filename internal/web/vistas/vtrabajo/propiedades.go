package vtrabajo

import (
	"jighub/internal/web/vistas/vbase"
)

// OrgPropertiesVM es la pestaña Propiedades de la organización.
type OrgPropertiesVM struct {
	vbase.OrgVM
	Props []vbase.PropertyField
}

// ProjectPropertiesVM es la pestaña Propiedades de los ajustes de un proyecto.
type ProjectPropertiesVM struct {
	vbase.ProjectSettingsVM
	Props     []vbase.PropertyField
	CanChange bool // sin archivar
}

// requiredHint es la ayuda bajo el campo de una propiedad obligatoria en los ajustes de un proyecto.
func requiredHint(required bool) string {
	if required {
		return "Obligatoria."
	}
	return ""
}
