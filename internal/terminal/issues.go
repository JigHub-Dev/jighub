package terminal

import (
	"net/http"
	"strconv"
	"time"
)

type comentario struct {
	ID         string      `json:"id"`
	Author     quienEsJSON `json:"author"`
	Body       string      `json:"body"`
	HiddenText bool        `json:"hidden_text"`
	CreatedAt  time.Time   `json:"created_at"`
	Anchor     *struct {
		Path  string `json:"path"`
		Line  int    `json:"line"`
		Start int    `json:"start"`
	} `json:"anchor"`
}

func (p *peticion) comentario(c comentario) {
	donde := ""
	if c.Anchor != nil {
		donde = linea(c.Anchor.Path) + ":" + strconv.Itoa(c.Anchor.Line)
		if c.Anchor.Start > 0 {
			donde = linea(c.Anchor.Path) + ":" + strconv.Itoa(c.Anchor.Start) + "-" + strconv.Itoa(c.Anchor.Line)
		}
	}
	id := ""
	if c.ID != "" {
		id = "id " + linea(c.ID)
	}
	p.di("\n%s", partes(arroba(c.Author.Handle), fecha(c.CreatedAt), donde, id))
	p.escondido(c.HiddenText)
	p.cuerpo(c.Body)
}

type issue struct {
	Number     int         `json:"number"`
	Title      string      `json:"title"`
	HiddenText bool        `json:"hidden_text"`
	Kind       string      `json:"kind"`
	State      string      `json:"state"`
	Reason     string      `json:"state_reason"`
	Author     quienEsJSON `json:"author"`
	Labels     []struct {
		Name string `json:"name"`
	} `json:"labels"`
	Assignees []quienEsJSON `json:"assignees"`
	Comments  int           `json:"comments"`
	Milestone string        `json:"milestone"`
	Type      string        `json:"type"`
	Status    string        `json:"status"`
	URL       string        `json:"url"`
	Body      string        `json:"body"`
	Visto     string        `json:"text_version"`
	Thread    []comentario  `json:"thread"`
	Next      string        `json:"thread_next_cursor"`
}

func (p *peticion) issueLinea(i issue) {
	etiquetas := ""
	for _, l := range i.Labels {
		etiquetas += "[" + linea(l.Name) + "]"
	}
	p.di("%s", partes("#"+strconv.Itoa(i.Number), linea(i.State), linea(i.Title), arroba(i.Author.Handle), etiquetas))
}

func (p *peticion) issues() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	q, err := p.pagina()
	if err != nil {
		return err
	}
	if v, ok := p.valores["buscar"]; ok {
		q.Set("q", v)
	}
	return lista(p, base+"/issues", q, "No hay issues que cumplan eso.", p.issueLinea)
}

// issueRuta es /projects/o/p/issues/n.
func (p *peticion) issueRuta() (string, error) {
	base, err := p.proyecto(0)
	if err != nil {
		return "", err
	}
	n, err := p.numeroArg(1)
	return base + "/issues/" + n, err
}

func (p *peticion) issueVer() error {
	ruta, err := p.issueRuta()
	if err != nil {
		return err
	}
	q, err := p.pagina()
	if err != nil {
		return err
	}
	return leer(p, ruta, q, func(i issue) {
		p.issueLinea(i)
		if i.Reason != "" {
			p.di("Cerrado como %s.", linea(i.Reason))
		}
		for _, a := range i.Assignees {
			p.di("Responsable: %s", arroba(a.Handle))
		}
		p.clasificacion(i)
		p.di("%s", linea(i.URL))
		p.escondido(i.HiddenText)
		p.cuerpo(i.Body)
		p.marcaDeTexto(i.Visto)
		for _, c := range i.Thread {
			p.comentario(c)
		}
		if i.Next != "" {
			p.di("\nHay más comentarios: --cursor %s", linea(i.Next))
		}
	})
}

func (p *peticion) issueAbrir() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	texto, err := p.texto("texto", false)
	if err != nil {
		return err
	}
	in := map[string]any{"title": p.valores["titulo"]}
	if p.valores["titulo"] == "" {
		return uso("Falta --titulo.")
	}
	if texto != "" {
		in["body"] = texto
	}
	if v := p.valores["plantilla"]; v != "" {
		in["template"] = v
	}
	return hecho(p, http.MethodPost, base+"/issues", nil, in, func(i issue) {
		p.di("Abierto el issue #%d: %s", i.Number, linea(i.URL))
	})
}

func (p *peticion) issueComentar() error {
	ruta, err := p.issueRuta()
	if err != nil {
		return err
	}
	texto, err := p.texto("texto", true)
	if err != nil {
		return err
	}
	return hecho(p, http.MethodPost, ruta+"/comments", nil, map[string]string{"body": texto}, func(struct{}) { p.di("Comentario publicado.") })
}

func (p *peticion) issueEstado(in map[string]any) error {
	ruta, err := p.issueRuta()
	if err != nil {
		return err
	}
	return hecho(p, http.MethodPatch, ruta, nil, in, func(i issue) { p.di("El issue #%d quedó %s.", i.Number, linea(i.State)) })
}

func (p *peticion) issueCerrar() error {
	in := map[string]any{"state": "closed"}
	switch m := p.valores["motivo"]; m {
	case "":
	case "resolved", "not_planned":
		in["state_reason"] = m
	default:
		return uso("--motivo es resolved o not_planned.")
	}
	return p.issueEstado(in)
}

func (p *peticion) issueReabrir() error {
	texto, err := p.texto("texto", false)
	if err != nil {
		return err
	}
	in := map[string]any{"state": "open"}
	if texto != "" {
		in["comment"] = texto
	}
	return p.issueEstado(in)
}
