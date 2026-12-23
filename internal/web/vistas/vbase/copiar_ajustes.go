package vbase

import (
	"jighub/internal/copiarajustes"
	"jighub/internal/secciones"
	"strings"
)

// CopyChoice es una casilla o una opción del formulario.
type CopyChoice struct {
	Value   string
	Label   string
	Checked bool
}

// CopySettingsVM es la pantalla.
type CopySettingsVM struct {
	OrgVM
	Sources []CopyChoice
	Targets []CopyChoice
	Kinds   []CopyChoice
	Max     int
	Report  *copiarajustes.Report // nil: todavía no se pidió nada
	Problem string
}

// sectionNames nombra esas secciones, en una línea.
func sectionNames(list []secciones.Section) string {
	names := make([]string, len(list))
	for i, sec := range list {
		names[i] = sec.Name()
	}
	return strings.Join(names, ", ")
}
