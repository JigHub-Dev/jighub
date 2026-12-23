package terminal

// Informe de soporte de la instalación: GET /api/v1/instance/support. Solo para la persona que la administra.

import (
	"net/http"
	"strings"
)

var ordenSoporte = orden{ruta: "instalacion soporte", hacer: (*peticion).instalacionSoporte,
	ayuda: "El informe de soporte: versión, ajustes, comprobaciones con su arreglo y colas, sin secretos ni datos personales. Para\nguardarlo: jh instalacion soporte > soporte.txt. Solo para quien administra la instalación, con un token sin recortar."}

func (p *peticion) instalacionSoporte() error {
	type informe struct {
		Filename string `json:"filename"`
		Report   string `json:"report"`
	}
	return hecho(p, http.MethodGet, "/api/v1/instance/support", nil, nil, func(x informe) {
		for _, l := range strings.Split(strings.TrimRight(x.Report, "\n"), "\n") {
			p.di("%s", limpiar(l)) // conserva la sangría del informe
		}
	})
}
