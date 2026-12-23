package vcodigo

import (
	"jighub/internal/analysis"
	"jighub/internal/web/vistas/vbase"
)

// AnalysisSettingsVM es la pantalla.
type AnalysisSettingsVM struct {
	PS       vbase.ProjectSettingsVM
	Severity string
	Coverage string // lo escrito en el campo
	Notify   bool
	All      bool // contar todo lo abierto, no solo lo nuevo
	Alert    string
	// Thresholds son los umbrales de las propuestas.
	Thresholds []analysis.Threshold
}
