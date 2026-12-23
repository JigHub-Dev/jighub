package vcodigo

import (
	"jighub/internal/autoria"
	"jighub/internal/web/vistas/vbase"
)

// hotWindows son las ventanas que ofrece la página; la primera es la de entrada.
var HotWindows = []int{30, 7, 90, 365}

// HotVM es la página de lo que más cambia en una carpeta.
type HotVM struct {
	vbase.Page
	L       vbase.CodeLinks
	Path    string
	Days    int
	Rows    []autoria.HotFile
	Pending bool
}

func hotHref(base, rel string) string {
	if rel == "" {
		return base + "/mas-cambiados"
	}
	return base + "/mas-cambiados/" + vbase.EscPath(rel)
}
