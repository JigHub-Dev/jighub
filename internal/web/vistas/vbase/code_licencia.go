package vbase

import (
	"jighub/internal/licencia"
)

// LicenciaResumenVM es la caja que acompaña al archivo de licencia de la raíz.
type LicenciaResumenVM struct {
	Nombre  string
	Resumen licencia.Resumen
}
