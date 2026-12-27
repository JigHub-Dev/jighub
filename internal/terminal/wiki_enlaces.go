package terminal

// «pagina rotos»: los enlaces de la wiki que no llevan a ninguna parte.

import "strconv"

func (p *peticion) paginasRotos() error {
	base, err := p.wikiRuta()
	if err != nil {
		return err
	}
	type informe struct {
		Links []struct {
			Slug       string `json:"slug"`
			Target     string `json:"target"`
			Image      bool   `json:"image"`
			Section    bool   `json:"section"`
			Suggestion string `json:"suggestion"`
		} `json:"links"`
		Checked int  `json:"checked"`
		Total   int  `json:"total"`
		More    bool `json:"more"`
	}
	return leer(p, base+"/broken-links", nil, func(r informe) {
		if len(r.Links) == 0 {
			p.di("No hay enlaces rotos.")
		}
		for _, l := range r.Links {
			nota := ""
			if l.Image {
				nota = "(imagen)"
			}
			if l.Section {
				nota = p.tr("(falta la sección)")
			}
			if l.Suggestion != "" {
				nota = partes(nota, p.tr("quizá ")+linea(l.Suggestion))
			}
			p.di("%s", partes(linea(l.Slug), linea(l.Target), nota))
		}
		if r.Checked < r.Total {
			p.di("Se revisaron %s de %s páginas: se miran hasta 8 MiB de texto.", strconv.Itoa(r.Checked), strconv.Itoa(r.Total))
		}
		if r.More {
			p.di("Hay más (salen como mucho 500): arregla estos y vuelve a pedirlos.")
		}
	})
}
