package terminal

// Las opciones de `gh issue list` y `gh pr list` para acotar una lista. Se escriben como calificadores de la búsqueda de la
// web, que es la que filtra: así no hay dos maneras de filtrar que puedan decir cosas distintas.

import (
	"slices"
	"strings"
)

// calificadores traduce las opciones dadas; cada par es la opción y su calificador en la búsqueda.
func (p *peticion) calificadores(pares ...[2]string) ([]string, error) {
	var out []string
	for _, par := range pares {
		opcion, calificador := par[0], par[1]
		v, dada := p.valores[opcion]
		if !dada {
			continue
		}
		valores := []string{v}
		if opcion == "etiqueta" { // varias: las que las tengan todas, como en gh
			valores = strings.Split(v, ",")
		}
		for _, x := range valores {
			x = strings.TrimSpace(x)
			if x == "" || strings.ContainsAny(x, "\"\n\r") {
				return nil, uso("--" + opcion + " va con un valor, sin comillas ni saltos de línea.")
			}
			if strings.ContainsAny(x, " \t,") {
				x = `"` + x + `"`
			}
			out = append(out, calificador+":"+x)
		}
	}
	return out, nil
}

var estadosDeBusqueda = []string{"open", "abierto", "abiertos", "closed", "cerrado", "cerrados"}

// consultaDeIssues junta --estado, los filtros y --buscar. Sin estado dicho en ninguno, los abiertos.
func consultaDeIssues(estado, buscar string, filtros []string) (string, error) {
	var partes []string
	if buscar != "" {
		partes = append(partes, buscar)
	}
	partes = append(partes, filtros...)
	switch estado {
	case "open", "closed":
		partes = append(partes, "is:"+estado) // va al final: gana a lo que diga --buscar
	case "all":
	case "":
		dicho := slices.ContainsFunc(strings.Fields(strings.ToLower(buscar)), func(t string) bool {
			nombre, valor, _ := strings.Cut(t, ":")
			return (nombre == "is" || nombre == "es") && slices.Contains(estadosDeBusqueda, valor)
		})
		if !dicho {
			partes = append(partes, "is:open")
		}
	default:
		return "", uso("--estado es open, closed o all.")
	}
	return strings.Join(partes, " "), nil
}
