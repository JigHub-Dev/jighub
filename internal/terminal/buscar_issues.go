package terminal

// Issues y propuestas de todos tus proyectos en una sola lista (docs/diseno/BUSCAR-ISSUES-Y-PROPUESTAS.md).

import "strconv"

func (p *peticion) buscarIssues() error {
	q, err := p.pagina()
	if err != nil {
		return err
	}
	q.Set("q", p.args[0])
	type hallado struct {
		Type     string     `json:"type"`
		Org      string     `json:"org"`
		Project  string     `json:"project"`
		Issue    *issue     `json:"issue"`
		Proposal *propuesta `json:"proposal"`
	}
	return lista(p, "/api/v1/search/issues", q, "Nada cumple eso en tus proyectos.", func(x hallado) {
		donde := linea(x.Org) + "/" + linea(x.Project)
		switch {
		case x.Type == "proposal" && x.Proposal != nil:
			y := x.Proposal
			p.di("%s", partes(donde+"#"+strconv.Itoa(y.Number), "propuesta", linea(y.State), linea(y.Title), arroba(y.Author)))
		case x.Type == "issue" && x.Issue != nil:
			y := x.Issue
			p.di("%s", partes(donde+"#"+strconv.Itoa(y.Number), "issue", linea(y.State), linea(y.Title), arroba(y.Author.Handle)))
		}
	})
}
