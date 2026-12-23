package vadmin

import (
	"jighub/internal/community"
	"jighub/internal/web/vistas/vbase"
)

// ReportFormVM es el formulario de un reporte: qué se reporta y por qué.
type ReportFormVM struct {
	vbase.Page
	What    string // «la cuenta @x», «la discusión …»
	Action  string
	Reasons []community.Reason
	Back    string
	Reason  string
	Detail  string
	Notice  string // a dónde llega: «quien mantiene el proyecto» o «quien administra la instalación»
}
