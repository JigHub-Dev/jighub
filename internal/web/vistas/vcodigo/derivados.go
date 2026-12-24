package vcodigo

import (
	"jighub/internal/web/vistas/vbase"
)

// ForksVM es la página de derivados de un proyecto: su origen (si es un derivado) y sus derivados.
type ForksVM struct {
	vbase.Page
	Ref       vbase.ProjectRef
	Origin    *vbase.OriginVM
	Forks     []vbase.CardVM
	CanDerive bool
	Total     int
	UpToDate  int // derivados que no le deben ningún cambio al original
}

// ForkFormVM es el formulario «Derivar».
type ForkFormVM struct {
	vbase.Page
	Ref     vbase.ProjectRef
	Orgs    []vbase.OrgChoice
	Slug    string
	Name    string
	Tx      string
	Error   string
	Private bool
	NoPlace string // sobre uno público y sin ninguna organización donde dejar el derivado: qué le pasa y qué puede hacer
}
