package vcodigo

import (
	"jighub/internal/web/vistas/vbase"
)

// VariosVM es la página; la lista y el editor los pinta la isla.
type VariosVM struct {
	vbase.Page
	RefBase string
	Handle  string
	Open    string // ?archivo= : ruta que se añade al llegar
	Tip     uint64
	Direct  bool
}
