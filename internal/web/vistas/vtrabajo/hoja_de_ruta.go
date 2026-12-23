package vtrabajo

import (
	hoja "jighub/internal/roadmap"
	"jighub/internal/web/vistas/vbase"
)

// RoadmapVM es el dato de las dos páginas.
type RoadmapVM struct {
	vbase.Page
	Road hoja.Roadmap
	// Org dice que junta varios proyectos: cada fila nombra el suyo.
	Org bool
	// Base es la del proyecto; vacía en la de la organización.
	Base string
	// Slug es la organización, en la suya.
	Slug string
	// IssuesOff: el proyecto tiene los issues apagados y la hoja solo lleva versiones.
	IssuesOff bool
}
