package vtrabajo

import (
	"jighub/internal/labels"
	"jighub/internal/web/vistas/vbase"
)

// LabelMergeVM es la página de fusión: sin Plan, se elige el destino; con Plan, se confirma.
type LabelMergeVM struct {
	vbase.Page
	From    labels.Label
	Targets []labels.Label
	Plan    *labels.Merge
	Error   string
}
