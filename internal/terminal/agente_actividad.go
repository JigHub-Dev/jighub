package terminal

// «jh agente actividad» y «jh agente resumen»: qué ha hecho un agente. Todo lo decide /api/v1.

import (
	"net/url"
	"strings"
	"time"
)

// cuentaYFiltros es el agente del primer argumento, listo para la ruta, y los filtros del periodo puestos sobre q.
func (p *peticion) cuentaYFiltros(q url.Values) (string, error) {
	nombre, err := p.cuentaRuta()
	if err != nil {
		return "", err
	}
	for opcion, campo := range map[string]string{"desde": "from", "hasta": "until", "dias": "days", "org": "org", "proyecto": "project", "tipo": "kind"} {
		if v := strings.TrimSpace(p.valores[opcion]); v != "" {
			q.Set(campo, v)
		}
	}
	return "/api/v1/agents/" + nombre + "/activity", nil
}

func (p *peticion) agenteActividad() error {
	q, err := p.pagina()
	if err != nil {
		return err
	}
	ruta, err := p.cuentaYFiltros(q)
	if err != nil {
		return err
	}
	return lista(p, ruta, q, "Nada en ese periodo, o nada que puedas leer.", func(x struct {
		At      time.Time `json:"at"`
		Kind    string    `json:"kind"`
		Org     string    `json:"org"`
		Project string    `json:"project"`
		Ref     string    `json:"ref"`
		Title   string    `json:"title"`
		State   string    `json:"state"`
	}) {
		donde := x.Project
		if donde == "" {
			donde = x.Org
		}
		estado := ""
		if x.State != "" {
			estado = "(" + p.enClaro(x.State) + ")"
		}
		p.di("%s", partes(fecha(x.At), linea(x.Kind), linea(donde), linea(x.Ref), linea(x.Title), estado))
	})
}

func (p *peticion) agenteResumen() error {
	q := url.Values{}
	ruta, err := p.cuentaYFiltros(q)
	if err != nil {
		return err
	}
	type cifra struct {
		Name  string `json:"name"`
		Count int    `json:"count"`
	}
	return leer(p, ruta+"/summary", q, func(d struct {
		Agent    string    `json:"agent"`
		From     time.Time `json:"from"`
		Until    time.Time `json:"until"`
		Org      string    `json:"org"`
		Total    int       `json:"total"`
		Kinds    []cifra   `json:"kinds"`
		Projects []cifra   `json:"projects"`
		Tokens   int64     `json:"tokens"`
	}) {
		solo := ""
		if d.Org != "" {
			solo = p.tr("solo lo de ") + linea(d.Org)
		}
		p.di("%s", partes("@"+linea(d.Agent), fecha(d.From)+" a "+fecha(d.Until), solo))
		p.di("Acciones: %d", d.Total)
		for _, grupo := range [][]cifra{d.Kinds, d.Projects} {
			for _, c := range grupo {
				p.di("  %s: %d", linea(c.Name), c.Count)
			}
		}
		if d.Tokens > 0 {
			p.di("Tokens enviados: %d", d.Tokens)
		}
	})
}
