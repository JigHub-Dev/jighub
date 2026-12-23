package terminal

// Los topes propios de una cuenta: /api/v1/instance/accounts/{usuario}/limits. Solo para quien administra la instalación.

import (
	"net/http"
	"net/url"
	"strings"
)

var ordenTopesCuenta = orden{ruta: "instalacion cuentas topes", args: "<usuario>", n: 1, hacer: (*peticion).instalacionCuentaTopes,
	ayuda: "El tope de espacio y de agentes de una cuenta.\nSolo para quien administra la instalación, con un token sin recortar."}

var ordenTopesCuentaQuitar = orden{ruta: "instalacion cuentas topes quitar", args: "<usuario> <espacio|agentes>", n: 2, hacer: (*peticion).instalacionCuentaTopesQuitar,
	ayuda: "Vuelve una cuenta al tope de la instalación; subirlo se hace en la web.\nSolo para quien administra la instalación, con un token sin recortar que lleve instance.manage."}

type topesDeCuenta struct {
	Handle  string `json:"handle"`
	Storage struct {
		BaseMB  int64 `json:"base_mb"`
		GrantMB int64 `json:"grant_mb"`
	} `json:"storage"`
	Agents struct {
		Base   int `json:"base"`
		Grant  int `json:"grant"`
		Active int `json:"active"`
	} `json:"agents"`
}

func (p *peticion) diTopesDeCuenta(x topesDeCuenta) {
	p.di("@%s", linea(x.Handle))
	p.di("Espacio: el de la instalación %d MB (0: sin tope), propio %d MB (0: ninguno).", x.Storage.BaseMB, x.Storage.GrantMB)
	p.di("Agentes: %d activos; el de la instalación %d (0: sin tope), propio %d (0: ninguno).", x.Agents.Active, x.Agents.Base, x.Agents.Grant)
}

// rutaTopesDeCuenta es la ruta de los topes de la cuenta dada como primer argumento.
func (p *peticion) rutaTopesDeCuenta() (string, error) {
	handle := strings.TrimPrefix(p.args[0], "@")
	if handle == "" || handle == "." || handle == ".." || strings.ContainsAny(handle, "/?#%") {
		return "", uso("La cuenta se da con su nombre de usuario.")
	}
	return "/api/v1/instance/accounts/" + url.PathEscape(handle) + "/limits", nil
}

func (p *peticion) instalacionCuentaTopes() error {
	ruta, err := p.rutaTopesDeCuenta()
	if err != nil {
		return err
	}
	return hecho(p, http.MethodGet, ruta, nil, nil, p.diTopesDeCuenta)
}

func (p *peticion) instalacionCuentaTopesQuitar() error {
	ruta, err := p.rutaTopesDeCuenta()
	if err != nil {
		return err
	}
	cual, ok := map[string]string{"espacio": "storage", "agentes": "agents"}[p.args[1]]
	if !ok {
		return uso("Di cuál quitar: espacio o agentes.")
	}
	return hecho(p, http.MethodDelete, ruta+"/"+cual, nil, nil, p.diTopesDeCuenta)
}
