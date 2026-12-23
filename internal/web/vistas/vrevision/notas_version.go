package vrevision

import (
	"jighub/internal/web/vistas/vbase"
)

// NoteSettingsVM es la pantalla.
type NoteSettingsVM struct {
	PS                vbase.ProjectSettingsVM
	Sections, Exclude string   // lo escrito en los dos campos
	Custom            bool     // las secciones son de este proyecto, no las de omisión
	Labels            []string // las etiquetas del proyecto, para escribirlas bien
	Alert             string
}
