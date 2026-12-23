package terminal

// La escala de estimación de un proyecto. La estimación de cada issue se pone con «issue clasificar --estimacion».

import (
	"net/http"
	"strconv"
	"strings"
)

type escalaEstimacion struct {
	Scale string `json:"scale"`
	Sizes []struct {
		Name   string `json:"name"`
		Points int    `json:"points"`
	} `json:"sizes"`
}

func (p *peticion) escala(e escalaEstimacion) {
	switch e.Scale {
	case "points":
		p.di("Se estima en puntos (0 a 999).")
	case "sizes":
		var tallas []string
		for _, t := range e.Sizes {
			tallas = append(tallas, linea(t.Name)+"="+strconv.Itoa(t.Points))
		}
		p.di("Se estima en tallas: %s.", strings.Join(tallas, " "))
	default:
		p.di("Este proyecto no usa estimaciones.")
	}
}

func (p *peticion) issueEstimaciones() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	return hecho(p, http.MethodGet, base+"/issues/estimates", nil, nil, p.escala)
}

func (p *peticion) issueEscala() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	escala, ok := map[string]string{"puntos": "points", "tallas": "sizes", "no": ""}[p.args[1]]
	if !ok {
		return uso("La escala es puntos, tallas o no.")
	}
	return hecho(p, http.MethodPut, base+"/issues/estimates", nil, map[string]any{"scale": escala}, p.escala)
}
