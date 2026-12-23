package terminal

// Cuánto te espera sin leer, por tipo y proyecto, sin la lista.

import (
	"maps"
	"net/url"
	"slices"
	"strconv"
)

func ordenesAvisosCuantos() []orden {
	return []orden{
		{ruta: "avisos cuantos", opts: "[--tipo t] [--proyecto org/proyecto]", valores: []string{"tipo", "proyecto"}, hacer: (*peticion).avisosCuantos,
			ayuda: "Cuánto te espera sin leer, por tipo y por proyecto."},
	}
}

func (p *peticion) avisosCuantos() error {
	q := url.Values{"summary": {"true"}}
	for opcion, campo := range map[string]string{"tipo": "type", "proyecto": "project"} {
		if v := p.valores[opcion]; v != "" {
			q.Set(campo, v)
		}
	}
	return leer(p, "/api/v1/user/notifications", q, func(d struct {
		Total     int            `json:"total"`
		ByType    map[string]int `json:"by_type"`
		ByProject map[string]int `json:"by_project"`
		Truncated bool           `json:"truncated"`
	}) {
		if d.Total == 0 {
			p.di("No te espera nada sin leer.")
			return
		}
		p.di("Sin leer: %s.", strconv.Itoa(d.Total))
		if d.Truncated {
			p.di("Hay más de lo que se llegó a contar.")
		}
		for _, k := range slices.Sorted(maps.Keys(d.ByType)) {
			p.di("%s", partes("tipo "+linea(k), strconv.Itoa(d.ByType[k])))
		}
		for _, k := range slices.Sorted(maps.Keys(d.ByProject)) {
			p.di("%s", partes("proyecto "+linea(k), strconv.Itoa(d.ByProject[k])))
		}
	})
}
