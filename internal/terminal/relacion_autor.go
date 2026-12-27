package terminal

// Qué es una cuenta de un proyecto. Todo lo decide /api/v1.

import (
	"net/url"
	"strings"
)

func ordenesRelacionAutor() []orden {
	return []orden{
		{ruta: "proyecto relacion", args: "<org/proyecto> <cuenta>", opts: "[--en issue/N|proposal/N|discussion/N]", n: 2, valores: []string{"en"}, hacer: (*peticion).proyectoRelacion,
			ayuda: "Si una cuenta mantiene el proyecto, es miembro, ya colaboró o es su primera vez, y de quién es un agente."},
	}
}

func (p *peticion) proyectoRelacion() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	q := url.Values{"user": {strings.TrimPrefix(strings.TrimSpace(p.args[1]), "@")}}
	if s := p.valores["en"]; s != "" {
		q.Set("subject", s)
	}
	return leer(p, base+"/relations", q, func(v struct {
		Data []struct {
			User    string `json:"user"`
			Label   string `json:"label"`
			AgentOf string `json:"agent_of"`
		} `json:"data"`
	}) {
		for _, r := range v.Data {
			label := r.Label
			if label == "" {
				label = p.tr("sin relación conocida")
			}
			if r.AgentOf != "" {
				label += p.tr(" (agente de @") + r.AgentOf + ")"
			}
			p.di("@%s: %s", linea(r.User), linea(label))
		}
	})
}
