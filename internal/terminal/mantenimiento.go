package terminal

// Mantenimiento de la instalación: /api/v1/instance/maintenance. Solo para la persona que la administra.

import "net/http"

var ordenMantenimiento = orden{ruta: "instalacion mantenimiento", hacer: (*peticion).instalacionMantenimiento,
	ayuda: "Si la instalación está en solo lectura y con qué aviso. Solo para quien administra la instalación, con un token sin recortar."}

var ordenMantenimientoActivar = orden{ruta: "instalacion mantenimiento activar", opts: "--aviso T", valores: []string{"aviso"}, hacer: (*peticion).instalacionMantenimientoActivar,
	ayuda: "Deja toda la instalación en solo lectura: nadie escribe (tampoco por jig) hasta «instalacion mantenimiento quitar».\nSolo para quien administra la instalación, con un token sin recortar que lleve instance.manage."}

var ordenMantenimientoQuitar = orden{ruta: "instalacion mantenimiento quitar", hacer: (*peticion).instalacionMantenimientoQuitar,
	ayuda: "Quita el mantenimiento: en unos segundos se vuelve a poder escribir.\nSolo para quien administra la instalación, con un token sin recortar que lleve instance.manage."}

type estadoMantenimiento struct {
	On      bool   `json:"on"`
	Message string `json:"message"`
}

func (p *peticion) diMantenimiento(x estadoMantenimiento) {
	if x.On {
		p.di("Mantenimiento encendido (solo lectura). Aviso: %s", linea(x.Message))
		return
	}
	p.di("Mantenimiento apagado.")
}

func (p *peticion) instalacionMantenimiento() error {
	return hecho(p, http.MethodGet, "/api/v1/instance/maintenance", nil, nil, p.diMantenimiento)
}

func (p *peticion) instalacionMantenimientoActivar() error {
	return hecho(p, http.MethodPut, "/api/v1/instance/maintenance", nil, map[string]string{"message": p.valores["aviso"]}, p.diMantenimiento)
}

func (p *peticion) instalacionMantenimientoQuitar() error {
	return hecho(p, http.MethodDelete, "/api/v1/instance/maintenance", nil, nil, p.diMantenimiento)
}
