package terminal

// «jh organizacion esperan»: lo que espera respuesta en los proyectos de una organización (GET …/orgs/{org}/awaiting-reply).

import (
	"net/url"
	"strconv"
	"time"
)

func (p *peticion) organizacionEsperan() error {
	ruta, err := p.rutaOrg("")
	if err != nil {
		return err
	}
	q := url.Values{}
	if v := p.valores["dias"]; v != "" {
		n, err := numero(v, "--dias")
		if err != nil {
			return err
		}
		q.Set("days", strconv.FormatUint(n, 10))
	}
	return leer(p, ruta+"/awaiting-reply", q, func(d struct {
		Days int  `json:"days"`
		More bool `json:"more"`
		Data []struct {
			Project string    `json:"project"`
			Reason  string    `json:"reason"`
			Kind    string    `json:"kind"`
			Number  int       `json:"number"`
			Title   string    `json:"title"`
			Author  string    `json:"author"`
			Since   time.Time `json:"since"`
			URL     string    `json:"url"`
		} `json:"data"`
	}) {
		if len(d.Data) == 0 {
			p.di("Nada espera respuesta desde hace más de %d días en los proyectos que mantienes.", d.Days)
			return
		}
		for _, x := range d.Data {
			cosa := p.tr(clasesDeEspera[x.Kind])
			if x.Number > 0 {
				cosa += " " + strconv.Itoa(x.Number)
			}
			p.di("%s", partes(linea(x.Project), cosa, p.tr(motivosDeEspera[x.Reason]), "desde "+fecha(x.Since), linea(x.Title), arroba(x.Author), linea(x.URL)))
		}
		if d.More {
			p.di("Hay más: sube --dias para ver solo lo más antiguo.")
		}
	})
}
