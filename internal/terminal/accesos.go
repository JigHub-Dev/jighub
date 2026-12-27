package terminal

// Revisión de accesos de la instalación: GET /api/v1/instance/accounts. Solo para la persona que la administra.

import (
	"cmp"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

var ordenAccesosInstalacion = orden{ruta: "instalacion cuentas", opts: "[--administran] [--sin-segundo-paso] [--sin-actividad DÍAS]",
	valores: []string{"sin-actividad"}, marcas: []string{"administran", "sin-segundo-paso"}, hacer: (*peticion).instalacionCuentas,
	ayuda: "Cada cuenta de la instalación y con qué entra, incluida la última versión de jh y de jig vista, sin correos ni nombres\ncompletos. Solo para quien administra la instalación, con un token sin recortar."}

func (p *peticion) instalacionCuentas() error {
	type lista struct {
		Total     int  `json:"total"`
		Truncated bool `json:"truncated"`
		Accounts  []struct {
			Handle     string `json:"handle"`
			Kind       string `json:"kind"`
			Admin      bool   `json:"admin"`
			Disabled   bool   `json:"disabled"`
			TOTP       bool   `json:"totp"`
			Passkeys   int    `json:"passkeys"`
			Sessions   int    `json:"sessions"`
			Tokens     int    `json:"tokens"`
			LastActive string `json:"last_active"`
			Clients    []struct {
				Client  string `json:"client"`
				Version string `json:"version"`
				SeenAt  string `json:"seen_at"`
			} `json:"clients"`
		} `json:"accounts"`
	}
	q := url.Values{}
	if p.marcas["administran"] {
		q.Set("admins", "true")
	}
	if p.marcas["sin-segundo-paso"] {
		q.Set("without_2fa", "true")
	}
	if d := p.valores["sin-actividad"]; d != "" {
		q.Set("inactive_days", d)
	}
	return hecho(p, http.MethodGet, "/api/v1/instance/accounts", q, nil, func(x lista) {
		for _, a := range x.Accounts {
			var clients []string
			for _, c := range a.Clients {
				clients = append(clients, fmt.Sprintf("%s %s (%.10s)", linea(c.Client), cmp.Or(linea(c.Version), p.tr("sin versión")), linea(c.SeenAt)))
			}
			p.di("%s (%s) administra=%t desactivada=%t código=%t passkeys=%d sesiones=%d tokens=%d última=%s clientes=%s",
				linea(a.Handle), linea(a.Kind), a.Admin, a.Disabled, a.TOTP, a.Passkeys, a.Sessions, a.Tokens, linea(a.LastActive),
				cmp.Or(strings.Join(clients, ", "), "ninguno visto"))
		}
		p.di("%d cuentas", x.Total)
		if x.Truncated {
			p.di("Hay más: la web las baja todas en /admin/cuentas.csv.")
		}
	})
}
