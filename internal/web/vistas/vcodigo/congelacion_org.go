package vcodigo

import (
	"jighub/internal/web/vistas/vbase"
)

// OrgFreezeVM es la página «Congelación» de una organización.
type OrgFreezeVM struct {
	vbase.OrgVM
	Rows  []OrgFreezeRow
	Form  FreezeForm
	Error string
}

// OrgFreezeRow es una congelación de la organización en la página.
type OrgFreezeRow struct {
	ID, Scope, From, Until, Reason, By, Projects string
	Active, Weekly                               bool
	Exempt                                       string
}
