package terminal

// Issues y propuestas de todos tus proyectos en una sola lista (docs/diseno/BUSCAR-ISSUES-Y-PROPUESTAS.md).

import (
	"strconv"
	"time"
)

// fechasDeLoHallado son las dos que dicen cuánto lleva algo esperando.
type fechasDeLoHallado struct {
	Creado time.Time `json:"created_at"`
	Movido time.Time `json:"updated_at"`
}

func (f fechasDeLoHallado) texto(p *peticion) string {
	if f.Creado.IsZero() || f.Movido.IsZero() {
		return ""
	}
	return p.tr("abierto ") + f.Creado.UTC().Format(time.DateOnly) + p.tr(", movido ") + f.Movido.UTC().Format(time.DateOnly)
}

func (p *peticion) buscarIssues() error {
	q, err := p.pagina()
	if err != nil {
		return err
	}
	q.Set("q", p.args[0])
	type hallado struct {
		Type    string `json:"type"`
		Org     string `json:"org"`
		Project string `json:"project"`
		Issue   *struct {
			issue
			fechasDeLoHallado
		} `json:"issue"`
		Proposal *struct {
			propuesta
			fechasDeLoHallado
		} `json:"proposal"`
	}
	pintar := func(x hallado) {
		donde := linea(x.Org) + "/" + linea(x.Project)
		switch {
		case x.Type == "proposal" && x.Proposal != nil:
			y := x.Proposal
			p.di("%s", partes(donde+"#"+strconv.Itoa(y.Number), p.tr("propuesta"), p.enClaraF(y.State), linea(y.Title), arroba(y.Author), p.marcasDePropuesta(y.Review, y.Check), y.texto(p)))
		case x.Type == "issue" && x.Issue != nil:
			y := x.Issue
			p.di("%s", partes(donde+"#"+strconv.Itoa(y.Number), "issue", p.enClaro(y.State), linea(y.Title), arroba(y.Author.Handle), y.texto(p)))
		}
	}
	return leer(p, "/api/v1/search/issues", q, func(pg struct {
		pagina[hallado]
		Hint string `json:"hint"`
	}) {
		for _, x := range pg.Data {
			pintar(x)
		}
		hay := pg.NextCursor != nil && *pg.NextCursor != ""
		if len(pg.Data) == 0 && !hay {
			p.di("Nada cumple eso en tus proyectos.")
			if pg.Hint != "" {
				p.di("%s", linea(pg.Hint))
			}
		}
		if hay {
			p.di("Hay más: --cursor %s", linea(*pg.NextCursor))
		}
	})
}
