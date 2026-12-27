package terminal

// «pagina cambios»: los últimos guardados de la wiki.

import (
	"strconv"
	"time"
)

func (p *peticion) paginaCambios() error {
	base, err := p.wikiRuta()
	if err != nil {
		return err
	}
	q, err := p.pagina()
	if err != nil {
		return err
	}
	type cambio struct {
		Slug string    `json:"slug"`
		Rev  int       `json:"rev"`
		Note string    `json:"note"`
		By   string    `json:"by"`
		At   time.Time `json:"at"`
	}
	return lista(p, base+"/changes", q, "La wiki no tiene cambios.", func(c cambio) {
		p.di("%s", partes(linea(c.Slug), "versión "+strconv.Itoa(c.Rev), fecha(c.At), arroba(c.By), p.notaDeWiki(c.Note)))
	})
}
