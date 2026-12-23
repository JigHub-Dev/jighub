package vcodigo

import (
	"jighub/internal/deps"
	"jighub/internal/web/vistas/vbase"
)

// DepsDependentsVM es el dato de la página.
type DepsDependentsVM struct {
	vbase.Page
	Base          string
	Published     []deps.Published
	Dependents    []DepsDependent
	Partial, More bool
}

// DepsDependent es una fila: un proyecto que tiene uno de los paquetes.
type DepsDependent struct {
	deps.Dependent
	Of string // organización/proyecto
}
