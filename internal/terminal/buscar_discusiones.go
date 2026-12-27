package terminal

// Las discusiones de todos tus proyectos en una sola lista, también las preguntas que esperan respuesta.

import (
	"net/url"
	"strconv"
)

func (p *peticion) buscarDiscusiones() error {
	q, err := p.pagina()
	if err != nil {
		return err
	}
	if v := p.valores["buscar"]; v != "" {
		q.Set("q", v)
	}
	if v := p.valores["estado"]; v != "" {
		q.Set("state", v)
	}
	if v := p.valores["autor"]; v != "" {
		q.Set("author", v)
	}
	if v := p.valores["organizacion"]; v != "" {
		q.Set("org", v)
	}
	if v := p.valores["tipo"]; v != "" {
		q.Set("kind", v)
	}
	switch {
	case p.marcas["sin-responder"] && p.marcas["respondidas"]:
		return uso("Elige --sin-responder o --respondidas.")
	case p.marcas["sin-responder"]:
		q.Set("answered", "false")
		if p.valores["estado"] == "" {
			q.Set("state", "abierta")
		}
	case p.marcas["respondidas"]:
		q.Set("answered", "true")
	}
	return p.listaHalladas(q, p.tr("Ninguna discusión cumple eso en tus proyectos."))
}

// listaHalladas pinta las discusiones que devuelve la búsqueda entre proyectos.
func (p *peticion) listaHalladas(q url.Values, vacio string) error {
	type hallada struct {
		discusionJSON
		Org     string `json:"org"`
		Project string `json:"project"`
	}
	return lista(p, "/api/v1/search/discussions", q, vacio, func(d hallada) {
		respuesta := ""
		switch {
		case d.Answered == nil:
		case *d.Answered:
			respuesta = "respondida"
		default:
			respuesta = p.tr("sin responder")
		}
		p.di("%s", partes(linea(d.Org)+"/"+linea(d.Project)+"#"+strconv.Itoa(d.Number), linea(d.Category), p.enClaraF(d.State), respuesta, linea(d.Title), arroba(d.Author.Handle)))
		if d.Snippet != "" {
			p.di("    %s", linea(d.Snippet))
		}
	})
}
