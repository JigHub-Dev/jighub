package terminal

// «pagina comparar»: lo que separa dos versiones de una página de la wiki.

import (
	"net/url"
)

func (p *peticion) paginaComparar() error {
	ruta, err := p.paginaRuta()
	if err != nil {
		return err
	}
	q := url.Values{}
	for opcion, campo := range map[string]string{"de": "from", "a": "to"} {
		if v, ok := p.valores[opcion]; ok {
			n, err := numero(v, "--"+opcion)
			if err != nil {
				return err
			}
			q.Set(campo, n10(n))
		}
	}
	type comparacion struct {
		From     int    `json:"from"`
		To       int    `json:"to"`
		Diff     string `json:"diff"`
		Added    int    `json:"added"`
		Removed  int    `json:"removed"`
		Compared bool   `json:"compared"`
		Hidden   bool   `json:"hidden_text"`
	}
	return leer(p, ruta+"/compare", q, func(c comparacion) {
		p.di("De la versión %d a la %d: +%d -%d", c.From, c.To, c.Added, c.Removed)
		switch {
		case !c.Compared:
			p.di("Los textos difieren y son demasiado grandes para compararlos línea a línea: léelos con «pagina ver --revision N».")
		case c.Diff == "":
			p.di("El texto es el mismo.")
		default:
			p.escondido(c.Hidden)
			p.cuerpo(c.Diff)
		}
	})
}
