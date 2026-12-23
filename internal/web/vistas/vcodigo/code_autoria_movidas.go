package vcodigo

import (
	"jighub/internal/web/vistas/vbase"
)

// movedTitle es lo que dice el signo de una línea movida.
func movedTitle(by uint64, from string) string {
	return "Movida tal cual en " + vbase.At(by) + " desde " + from
}
