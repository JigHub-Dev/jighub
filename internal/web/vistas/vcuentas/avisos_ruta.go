package vcuentas

import (
	"jighub/internal/web/vistas/vbase"
)

type PathWatchVM struct {
	vbase.Page
	Base  string // la dirección de esta página
	Paths []PathWatchRow
	// Lo seguido dentro de los archivos (avisos_codigo.go), lo que viene escrito en la dirección y a dónde va el formulario.
	Code                                     []CodeWatchRow
	CodeAction, PrePath, PreSymbol, PreLines string
}

type PathWatchRow struct{ Path, History string }
