package vbase

import (
	"jighub/internal/copiarorg"
)

// OrgConfigVM es la pantalla.
type OrgConfigVM struct {
	OrgVM
	From    string
	Report  *copiarorg.Report // nil: todavía no se pidió nada
	Result  *copiarorg.Result // nil: todavía no se copió nada
	Problem string
}
