package vbase

import (
	"jighub/internal/copiarajustes"
)

// SwarmCopyVM es la pantalla.
type SwarmCopyVM struct {
	PS      ProjectSettingsVM
	Sources []CopyChoice
	Kinds   []CopyChoice
	Report  *copiarajustes.Report // nil: todavía no se pidió nada; si no, con un solo resultado
	Problem string
}
