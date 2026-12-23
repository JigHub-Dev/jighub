package terminal

// Suspender una cuenta y levantar la suspensión. Solo para quien administra la instalación.

import (
	"net/http"
	"net/url"
	"strings"
)

const paraSuspender = "\nSolo para quien administra la instalación, con un token sin recortar que lleve instance.manage."

var ordenCuentaSuspender = orden{ruta: "instalacion cuentas suspender", args: "<usuario>", n: 1, opts: "--motivo TEXTO", valores: []string{"motivo"},
	hacer: (*peticion).instalacionCuentaSuspender,
	ayuda: "Suspende a una persona: cierra sus sesiones, tokens, agentes y aplicaciones y deja en privado sus organizaciones sin otra dueña. No borra nada." + paraSuspender}

var ordenCuentaLevantar = orden{ruta: "instalacion cuentas levantar", args: "<usuario>", n: 1, hacer: (*peticion).instalacionCuentaLevantar,
	ayuda: "Levanta la suspensión de una persona y devuelve lo que cerró." + paraSuspender}

// rutaDeCuenta es la ruta de una acción sobre la cuenta dada como argumento.
func (p *peticion) rutaDeCuenta(accion string) (string, error) {
	handle := strings.TrimPrefix(p.args[0], "@")
	if handle == "" || handle == "." || handle == ".." || strings.ContainsAny(handle, "/?#%") {
		return "", uso("La cuenta se da con su nombre de usuario.")
	}
	return "/api/v1/instance/accounts/" + url.PathEscape(handle) + "/" + accion, nil
}

func (p *peticion) instalacionCuentaSuspender() error {
	ruta, err := p.rutaDeCuenta("suspend")
	if err != nil {
		return err
	}
	motivo := strings.TrimSpace(p.valores["motivo"])
	if motivo == "" {
		return uso("Di por qué con --motivo.")
	}
	return hecho(p, http.MethodPost, ruta, nil, map[string]string{"reason": motivo}, func(struct{}) { p.di("Cuenta suspendida.") })
}

func (p *peticion) instalacionCuentaLevantar() error {
	ruta, err := p.rutaDeCuenta("unsuspend")
	if err != nil {
		return err
	}
	return hecho(p, http.MethodPost, ruta, nil, nil, func(struct{}) { p.di("Suspensión levantada.") })
}
