package terminal

// Proyectos que piden ayuda. Todo lo decide /api/v1.

import (
	"net/http"

	"jighub/internal/terminalid"
)

func ordenesPideAyuda() []orden {
	return []orden{
		{ruta: "piden-ayuda", opts: "[--lenguaje L] [--todo] " + optPagina, valores: append([]string{"lenguaje"}, paginadas...), marcas: []string{"todo"}, hacer: (*peticion).pidenAyuda,
			ayuda: "Proyectos que marcaron que buscan ayuda, con sus tareas libres para empezar. Con --todo, también los internos y privados que lees."},
	}
}

func (p *peticion) pidenAyuda() error {
	q, err := p.pagina()
	if err != nil {
		return err
	}
	if v := p.valores["lenguaje"]; v != "" {
		q.Set("lenguaje", v)
	}
	if p.marcas["todo"] {
		q.Set("donde", "todo")
	}
	return hecho(p, http.MethodGet, "/api/v1/starters/projects", q, nil, func(l struct {
		Data []struct {
			Org         string `json:"org"`
			Project     string `json:"project"`
			Description string `json:"description"`
			Tasks       int    `json:"tasks"`
			Offered     bool   `json:"offered"`
		} `json:"data"`
		Next string `json:"next_cursor"`
	}) {
		if len(l.Data) == 0 {
			p.di("Ningún proyecto pide ayuda con ese filtro.")
		}
		for _, x := range l.Data {
			mine := ""
			if x.Offered {
				mine = p.tr(" (ya te ofreciste)")
			}
			p.di("%s/%s  tareas libres: %d%s", linea(x.Org), linea(x.Project), x.Tasks, mine)
			if x.Description != "" {
				p.di("  %s", linea(x.Description))
			}
		}
		if len(l.Data) > 0 {
			p.di("Para ofrecerte: %s proyecto ofrecer-ayuda <org/proyecto> \"en qué\".", terminalid.Nombre)
		}
		if l.Next != "" {
			p.di("Hay más: --cursor %s", linea(l.Next))
		}
	})
}
