package terminal

// Desactivar y reactivar una cuenta: POST /api/v1/instance/accounts/{handle}/disable y …/enable.

import (
	"net/http"
	"net/url"
	"strings"
)

var ordenCuentaDesactivar = orden{ruta: "instalacion cuentas desactivar", args: "<usuario>", n: 1, hacer: (*peticion).instalacionCuentaDesactivar,
	ayuda: "Desactiva una cuenta: se cortan sus sesiones, tokens, aplicaciones y máquinas. No borra nada. Solo para quien administra la\ninstalación, con un token sin recortar que lleve instance.manage."}

var ordenCuentaReactivar = orden{ruta: "instalacion cuentas reactivar", args: "<usuario>", n: 1, hacer: (*peticion).instalacionCuentaReactivar,
	ayuda: "Reactiva una cuenta desactivada; lo revocado sigue revocado. Solo para quien administra la instalación, con un token sin\nrecortar que lleve instance.manage."}

func (p *peticion) instalacionCuentaDesactivar() error { return p.cambiarEstadoDeCuenta("disable") }

func (p *peticion) instalacionCuentaReactivar() error { return p.cambiarEstadoDeCuenta("enable") }

func (p *peticion) cambiarEstadoDeCuenta(que string) error {
	type estado struct {
		Handle   string `json:"handle"`
		Disabled bool   `json:"disabled"`
	}
	ruta := "/api/v1/instance/accounts/" + url.PathEscape(strings.TrimPrefix(p.args[0], "@")) + "/" + que
	return hecho(p, http.MethodPost, ruta, nil, nil, func(x estado) {
		if x.Disabled {
			p.di("Desactivada: %s", linea(x.Handle))
			return
		}
		p.di("Reactivada: %s", linea(x.Handle))
	})
}
