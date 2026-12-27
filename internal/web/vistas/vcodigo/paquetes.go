package vcodigo

import (
	"jighub/internal/packages"
	"jighub/internal/web/vistas/vbase"
)

// PkgRow es un paquete en una lista.
type PkgRow struct {
	Name, Format, Latest, Project, Href string
	Downloads                           int64
}

// PkgListVM es la lista de paquetes de un proyecto.
type PkgListVM struct {
	vbase.Page
	Org, Project, Help string // Help: cómo publicar en cada formato
	Items              []PkgRow
	// OrgList: la lista de la organización le contesta a quien mira (orgPackages da 404 a quien no es de ella y no ve ninguno).
	OrgList bool
}

// OrgPkgVM es la lista de paquetes de una organización: solo los que quien mira puede leer.
type OrgPkgVM struct {
	vbase.Page
	Org   string
	Items []PkgRow
}

// PkgVM es la ficha de un paquete.
type PkgVM struct {
	vbase.Page
	Base, Org, Full, Format, Name string
	Versions                      []packages.Version
	Selected                      packages.Version
	Readme                        string // HTML saneado
	Keep                          int
	Downloads                     int64
	CanRetract, CanSettings       bool
	SetupTitle, Setup, Install    string
}
