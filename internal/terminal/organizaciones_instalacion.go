package terminal

// Las organizaciones de la instalación: GET /api/v1/instance/organizations. Solo para la persona que la administra.

import (
	"net/http"
	"net/url"
	"strings"
)

var ordenOrgsInstalacion = orden{ruta: "instalacion organizaciones", opts: "[--sin-dueno] [--buscar TEXTO]",
	valores: []string{"buscar"}, marcas: []string{"sin-dueno"}, hacer: (*peticion).instalacionOrgs,
	ayuda: "Todas las organizaciones de la instalación con sus miembros, proyectos y dueños activos. Solo para quien administra la\ninstalación, con un token sin recortar."}

func (p *peticion) instalacionOrgs() error {
	type lista struct {
		Total         int  `json:"total"`
		Truncated     bool `json:"truncated"`
		Organizations []struct {
			Slug     string   `json:"slug"`
			Members  int      `json:"members"`
			Projects int      `json:"projects"`
			Owners   []string `json:"owners"`
		} `json:"organizations"`
	}
	q := url.Values{}
	if p.marcas["sin-dueno"] {
		q.Set("ownerless", "true")
	}
	if t := p.valores["buscar"]; t != "" {
		q.Set("q", t)
	}
	return hecho(p, http.MethodGet, "/api/v1/instance/organizations", q, nil, func(x lista) {
		for _, o := range x.Organizations {
			owners := strings.Join(o.Owners, ", ")
			if owners == "" {
				owners = "nadie"
			}
			p.di("%s miembros=%d proyectos=%d dueños=%s", linea(o.Slug), o.Members, o.Projects, linea(owners))
		}
		p.di("%d organizaciones", x.Total)
		if x.Truncated {
			p.di("Hay más: acota con --buscar.")
		}
	})
}
