package vcodigo

import (
	"jighub/internal/web/vistas/vbase"
)

// ZoneGroup es una zona que toca una comparación, con cuántos de sus archivos caen en ella.
type ZoneGroup struct {
	Note  vbase.ZoneNote
	Files int
}
