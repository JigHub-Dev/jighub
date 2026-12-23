package terminal

// «pagina enlazan»: qué páginas llevan a una.

import (
	"net/http"
	"net/url"
)

func (p *peticion) paginaEnlazan() error {
	base, err := p.wikiRuta()
	if err != nil {
		return err
	}
	type informe struct {
		Links []struct {
			Slug  string `json:"slug"`
			Title string `json:"title"`
		} `json:"links"`
		Checked int `json:"checked"`
		Total   int `json:"total"`
		Old     int `json:"outdated"`
	}
	return hecho(p, http.MethodGet, base+"/pages/"+url.PathEscape(p.args[1])+"/backlinks", nil, nil, func(r informe) {
		if len(r.Links) == 0 {
			p.di("Ninguna página enlaza a esa.")
		}
		for _, l := range r.Links {
			p.di("%s", partes(linea(l.Slug), linea(l.Title)))
		}
		if r.Old > 0 {
			p.di("Páginas que usan un nombre anterior: %d. «jh pagina actualizar-enlaces» les cambia el enlace.", r.Old)
		}
		if r.Total > r.Checked {
			p.di("Se miraron %d de %d páginas: se miran hasta 8 MiB de texto.", r.Checked, r.Total)
		}
	})
}
