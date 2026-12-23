package vrevision

import (
	"jighub/internal/web/vistas/vbase"
)

// Los campos del formulario: «archivo:<ruta>» lleva el número de su grupo (0: se queda) y «titulo-<n>», el título del grupo.
const (
	SplitFileField  = "archivo:"
	SplitTitleField = "titulo-"
)

// PropSplitVM es el formulario de reparto. Titles tiene una entrada por grupo que se puede usar.
type PropSplitVM struct {
	Page            vbase.Page
	Base, Alert     string
	Number, Version int
	Files           []PropSplitRow
	Titles          []string
	Chained         bool
}

// PropSplitRow es un archivo y el grupo al que va (0: se queda).
type PropSplitRow struct {
	Path  string
	Group int
}
