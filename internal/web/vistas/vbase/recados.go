package vbase

import (
	"jighub/internal/issues"
)

// ErrandsVM es el dato de la página «Recados a agentes».
type ErrandsVM struct {
	Page
	Base    string // /org/proyecto
	Rows    []ErrandRow
	Agent   string // a quién viene puesto el formulario
	CanSend bool
}

// ErrandRow es un recado y en qué está.
type ErrandRow struct {
	issues.Errand
	State string
}
