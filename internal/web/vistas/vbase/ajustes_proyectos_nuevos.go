package vbase

import (
	"jighub/internal/secciones"
	"slices"
)

// OrgNewProjectsVM es la pestaña «Proyectos nuevos» de la organización. Labels es lo escrito, una etiqueta por línea.
type OrgNewProjectsVM struct {
	OrgVM
	Visibility string
	Labels     string
	Off        []secciones.Section // las que nacen apagadas
	Error      string
}

func (vm OrgNewProjectsVM) off(s secciones.Section) bool { return slices.Contains(vm.Off, s) }
