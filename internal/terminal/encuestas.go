package terminal

// Votar en discusiones y en sus encuestas desde «jh». Los agentes reciben del servidor que votan las personas.

import (
	"net/http"
	"strconv"
	"strings"
)

type encuestaJSON struct {
	Closed   bool   `json:"closed"`
	ClosesAt string `json:"closes_at"`
	Multiple bool   `json:"multiple"`
	Voters   int    `json:"voters"`
	Total    int    `json:"total"`
	Voted    bool   `json:"voted"`
	Options  []struct {
		Number int    `json:"number"`
		Label  string `json:"label"`
		Votes  int    `json:"votes"`
		Mine   bool   `json:"mine"`
	} `json:"options"`
}

func (p *peticion) encuesta(e *encuestaJSON) {
	if e == nil {
		return
	}
	estado := "abierta"
	if e.Closed {
		estado = "cerrada"
	}
	if e.ClosesAt != "" && !e.Closed {
		estado += ", cierra " + linea(e.ClosesAt)
	}
	if e.Multiple {
		p.di("Encuesta %s de varias respuestas, %d personas y %d votos:", estado, e.Voters, e.Total)
	} else {
		p.di("Encuesta %s, %d votos:", estado, e.Total)
	}
	for _, o := range e.Options {
		tuyo := ""
		if o.Mine {
			tuyo = p.tr(" (tu voto)")
		}
		p.di("  %d. %s: %d%s", o.Number, linea(o.Label), o.Votes, tuyo)
	}
}

func (p *peticion) discusionVotar() error {
	ruta, err := p.discusionRuta()
	if err != nil {
		return err
	}
	metodo := http.MethodPost
	if p.marcas["quitar"] {
		metodo = http.MethodDelete
	}
	return hecho(p, metodo, ruta+"/vote", nil, nil, func(v struct {
		Voted bool `json:"voted"`
		Votes int  `json:"votes"`
	}) {
		if v.Voted {
			p.di("Tu voto está puesto: %d votos.", v.Votes)
			return
		}
		p.di("Sin tu voto: %d votos.", v.Votes)
	})
}

func (p *peticion) discusionEncuesta() error {
	ruta, err := p.discusionRuta()
	if err != nil {
		return err
	}
	opcion, pedidas := p.valores["votar"], 0
	for _, dado := range []bool{opcion != "", p.marcas["quitar"], p.marcas["cerrar"], p.marcas["reabrir"]} {
		if dado {
			pedidas++
		}
	}
	if pedidas > 1 {
		return uso("Elige una: --votar, --quitar, --cerrar o --reabrir.")
	}
	mostrar := func(e encuestaJSON) { p.encuesta(&e) }
	switch {
	case opcion != "":
		var elegidas []int
		for _, v := range strings.Split(opcion, ",") {
			n, err := strconv.Atoi(strings.TrimSpace(v))
			if err != nil || n < 1 {
				return uso("--votar lleva el número de la opción, o varios separados por comas.")
			}
			elegidas = append(elegidas, n)
		}
		var cuerpo any = map[string]int{"option": elegidas[0]}
		if len(elegidas) > 1 {
			cuerpo = map[string][]int{"options": elegidas}
		}
		return hecho(p, http.MethodPut, ruta+"/poll/vote", nil, cuerpo, mostrar)
	case p.marcas["quitar"]:
		return hecho(p, http.MethodDelete, ruta+"/poll/vote", nil, nil, mostrar)
	case p.marcas["cerrar"], p.marcas["reabrir"]:
		return hecho(p, http.MethodPatch, ruta+"/poll", nil, map[string]bool{"closed": p.marcas["cerrar"]}, mostrar)
	}
	return leer(p, ruta, nil, func(d discusionJSON) {
		if d.Poll == nil {
			p.di("Esa discusión no tiene encuesta.")
			return
		}
		p.encuesta(d.Poll)
	})
}
