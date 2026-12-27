package terminal

// «jh organizacion resumen»: el resumen de un periodo de una organización (GET …/orgs/{org}/pulse).

import "net/url"

type cifrasOrgJSON struct {
	Landed            int `json:"landed"`
	Verified          int `json:"verified"`
	Pending           int `json:"pending"`
	Reverted          int `json:"reverted"`
	IssuesOpened      int `json:"issues_opened"`
	IssuesClosed      int `json:"issues_closed"`
	DiscussionsOpened int `json:"discussions_opened"`
	DiscussionsClosed int `json:"discussions_closed"`
	Releases          int `json:"releases"`
}

func (p *peticion) cifrasOrg(titulo string, c cifrasOrgJSON) {
	p.di("%s: %d en verde, %d sin probar, %d revertidos; issues %d abiertos y %d cerrados; discusiones %d abiertas y %d cerradas; %d versiones",
		titulo, c.Verified, c.Pending, c.Reverted, c.IssuesOpened, c.IssuesClosed, c.DiscussionsOpened, c.DiscussionsClosed, c.Releases)
}

func (p *peticion) organizacionResumen() error {
	ruta, err := p.rutaOrg("")
	if err != nil {
		return err
	}
	q := url.Values{}
	if err := p.diasOpcion(q); err != nil {
		return err
	}
	for opcion, campo := range map[string]string{"desde": "since", "hasta": "until"} {
		if v := p.valores[opcion]; v != "" {
			q.Set(campo, v)
		}
	}
	if p.marcas["csv"] {
		return p.respuestaCSV(ruta+"/pulse", q)
	}
	return leer(p, ruta+"/pulse", q, func(x struct {
		Responses saludRespuestaJSON `json:"response_health"`
		Totals    cifrasOrgJSON      `json:"totals"`
		Visible   int                `json:"visible"`
		Active    int                `json:"active"`
		Projects  []struct {
			Project string        `json:"project"`
			Counts  cifrasOrgJSON `json:"counts"`
		} `json:"projects"`
		Releases []struct {
			Project string `json:"project"`
			Tag     string `json:"tag"`
		} `json:"releases"`
	}) {
		p.di("Se movieron %d de %d proyectos que puedes ver.", x.Active, x.Visible)
		p.cifrasOrg(p.tr("En total"), x.Totals)
		p.saludRespuesta(x.Responses)
		for _, pr := range x.Projects {
			p.cifrasOrg("  "+linea(pr.Project), pr.Counts)
		}
		if len(x.Releases) > 0 {
			p.di("Versiones publicadas:")
			for _, v := range x.Releases {
				p.di("  %s %s", linea(v.Project), linea(v.Tag))
			}
		}
	})
}
