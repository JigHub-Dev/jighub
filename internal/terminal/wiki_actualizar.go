package terminal

// «pagina actualizar-enlaces»: tras renombrar una página, cambiar los enlaces que aún usan su nombre anterior.

import (
	"net/http"
	"net/url"
)

func (p *peticion) paginaActualizarEnlaces() error {
	base, err := p.wikiRuta()
	if err != nil {
		return err
	}
	type informe struct {
		Updated []struct {
			Slug  string `json:"slug"`
			Title string `json:"title"`
		} `json:"updated"`
		Skipped []struct {
			Slug string `json:"slug"`
			Why  string `json:"why"`
		} `json:"skipped"`
		Checked int `json:"checked"`
		Total   int `json:"total"`
	}
	return hecho(p, http.MethodPost, base+"/pages/"+url.PathEscape(p.args[1])+"/relink", nil, nil, func(r informe) {
		if len(r.Updated) == 0 && len(r.Skipped) == 0 {
			p.di("No había enlaces con un nombre anterior.")
		}
		for _, u := range r.Updated {
			p.di("Actualizada: %s", partes(linea(u.Slug), linea(u.Title)))
		}
		for _, s := range r.Skipped {
			p.di("Sin cambiar: %s", partes(linea(s.Slug), linea(s.Why)))
		}
		if r.Total > r.Checked {
			p.di("Se miraron %d de %d páginas: se miran hasta 8 MiB de texto.", r.Checked, r.Total)
		}
	})
}
