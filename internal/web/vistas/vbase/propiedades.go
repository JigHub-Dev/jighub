package vbase

import (
	"context"
	"jighub/internal/authz"
	"jighub/internal/textos"
	"jighub/internal/web/ui"
	"slices"
)

// propertyParam es el nombre del campo de una propiedad en los formularios y en la dirección del filtro.
const PropertyParam = "prop-"

// unsetProperty es lo que manda el filtro para «Sin valor». Es un carácter invisible: ningún valor puede llevarlo
// (accounts.propertyText los rechaza), así que no se confunde con uno.
const UnsetProperty = "\u2063"

// PropertyField es una propiedad en un formulario.
type PropertyField struct {
	ID    string
	Name  string
	List  bool
	Value string
	// Options son los valores que se pueden elegir; OptionsText, los de la definición, uno por línea.
	Options     []string
	OptionsText string
	Required    bool
	Default     string
}

// PropertyFilterVM es el filtro de la lista de proyectos.
type PropertyFilterVM struct {
	Fields []PropertyField
	Active bool // hay algún filtro puesto
}

// withPropertiesTab pone la pestaña de ajustes solo a quien es de la organización: a los demás la página no les existe.
func withPropertiesTab(ctx context.Context, vm ProjectSettingsVM, tabs []ui.TabItem) []ui.TabItem {
	if vm.OrgRole == authz.RoleNone {
		return tabs
	}
	at := len(tabs)
	for i, t := range tabs {
		if t.Key == "acceso" {
			at = i + 1
		}
	}
	return slices.Insert(tabs, at, ui.TabItem{Key: "propiedades", Label: textos.CuentasEntrarTabPropiedades.T(ctx), Href: vm.Ref.Base() + "/ajustes/propiedades"})
}
