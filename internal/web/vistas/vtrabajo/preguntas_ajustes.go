package vtrabajo

import (
	"jighub/internal/web/vistas/vbase"
)

// QuestionLimitsVM es la pantalla.
type QuestionLimitsVM struct {
	PS     vbase.ProjectSettingsVM
	Fields []QuestionLimitField
	Alert  string
}

// QuestionLimitField es una de las cifras: lo guardado (o lo escrito), su margen y la de fábrica.
type QuestionLimitField struct {
	Name, Label, Value string
	Max, Default       int
}
