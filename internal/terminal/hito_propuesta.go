package terminal

// El hito de una propuesta.

import (
	"net/http"
	"strings"
)

func ordenesHitoPropuesta() []orden {
	return []orden{
		{ruta: "propuesta hito", args: "<org/proyecto> <número>", opts: "[--poner T | --quitar]", n: 2, valores: []string{"poner"}, marcas: []string{"quitar"},
			hacer: (*peticion).propuestaHito, ayuda: "El hito de una propuesta. --poner lo pone por su título o su id, --quitar lo quita; sin ninguno dice cuál tiene."},
	}
}

type hitoDePropuesta struct {
	Milestone *struct {
		Title string `json:"title"`
		State string `json:"state"`
	} `json:"milestone"`
}

func (p *peticion) propuestaHito() error {
	ruta, err := p.propuestaRuta()
	if err != nil {
		return err
	}
	decir := func(x hitoDePropuesta) {
		switch {
		case x.Milestone == nil:
			p.di("Sin hito.")
		case x.Milestone.State == "closed":
			p.di("Hito: %s (cerrado)", linea(x.Milestone.Title))
		default:
			p.di("Hito: %s", linea(x.Milestone.Title))
		}
	}
	titulo, pone := p.valores["poner"]
	titulo = strings.TrimSpace(titulo)
	switch {
	case pone && p.marcas["quitar"]:
		return uso("--poner y --quitar no van juntos.")
	case pone && titulo == "":
		return uso("Di qué hito con --poner, o usa --quitar.")
	case pone || p.marcas["quitar"]:
		return hecho(p, http.MethodPut, ruta+"/milestone", nil, map[string]any{"milestone": titulo}, decir)
	}
	return leer(p, ruta, nil, decir)
}
