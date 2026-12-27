package terminal

// Límites de peticiones de la instalación: /api/v1/instance/limits. Solo para la persona que la administra.

import (
	"net/http"
	"net/url"
	"strconv"
)

var ordenLimitesInstalacion = orden{ruta: "instalacion limites", hacer: (*peticion).instalacionLimites,
	ayuda: "Los límites de peticiones por minuto de la instalación: lo que rige, lo configurado y lo puesto. Solo para quien la\nadministra, con un token sin recortar."}

var ordenLimitePoner = orden{ruta: "instalacion limites poner", args: "<límite> <peticiones por minuto>", n: 2, hacer: (*peticion).instalacionLimitePoner,
	ayuda: "Cambia un límite (web, token, account, anonymous, org_agents, org o mcp) sin reiniciar; 0 es sin tope donde se admite.\nPide un token sin recortar que lleve instance.manage."}

var ordenLimiteQuitar = orden{ruta: "instalacion limites quitar", args: "<límite>", n: 1, hacer: (*peticion).instalacionLimiteQuitar,
	ayuda: "Devuelve un límite a lo configurado en el servidor. Pide un token sin recortar que lleve instance.manage."}

type limitesInstalacion struct {
	Limits []struct {
		Key        string `json:"key"`
		PerMinute  int    `json:"per_minute"`
		Configured int    `json:"configured"`
		Override   *int   `json:"override"`
	} `json:"limits"`
}

func (p *peticion) diLimitesInstalacion(x limitesInstalacion) {
	por := func(n int) string {
		if n == 0 {
			return p.tr("sin tope")
		}
		return strconv.Itoa(n) + p.tr(" por minuto")
	}
	for _, l := range x.Limits {
		changed := ""
		if l.Override != nil {
			changed = p.tr(" (puesto por la administración; configurado: ") + por(l.Configured) + ")"
		}
		p.di("%s: %s%s", linea(l.Key), por(l.PerMinute), changed)
	}
}

func (p *peticion) instalacionLimites() error {
	return hecho(p, http.MethodGet, "/api/v1/instance/limits", nil, nil, p.diLimitesInstalacion)
}

func (p *peticion) instalacionLimitePoner() error {
	n, err := strconv.Atoi(p.args[1])
	if err != nil {
		return uso("Las peticiones por minuto son un número.")
	}
	return hecho(p, http.MethodPut, "/api/v1/instance/limits/"+url.PathEscape(p.args[0]), nil, map[string]int{"per_minute": n}, p.diLimitesInstalacion)
}

func (p *peticion) instalacionLimiteQuitar() error {
	return hecho(p, http.MethodDelete, "/api/v1/instance/limits/"+url.PathEscape(p.args[0]), nil, nil, p.diLimitesInstalacion)
}
