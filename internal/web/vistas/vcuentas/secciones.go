package vcuentas

import (
	"jighub/internal/web/vistas/vbase"
)

// SectionsVM es el dato de Ajustes → Secciones.
type SectionsVM struct {
	vbase.ProjectSettingsVM
	CanChange bool // una persona que administra el proyecto, y sin archivar
	// EstimateScale es la escala de estimación de sus issues (internal/issues/estimaciones.go); vacía si no estima.
	EstimateScale string
}
