package terminal

// El espacio de un proyecto: qué ocupa, desglosado (GET …/space), y cuánto liberaría borrar lo antiguo de las ejecuciones
// (GET …/space/cleanup). Borrar no tiene orden: es de una persona, en la web.

import (
	"fmt"
	"net/url"
	"strings"
)

func ordenesEspacio() []orden {
	return []orden{
		{ruta: "espacio ver", args: "<org/proyecto>", n: 1, hacer: (*peticion).espacioVer,
			ayuda: "Qué ocupa un proyecto, desglosado: código, versiones, paquetes, ejecuciones, propuestas y demás. Para quien lo administra."},
		{ruta: "espacio proponer", args: "<org/proyecto>", opts: "[--dias N] [--solo-archivos]", n: 1, valores: []string{"dias"}, marcas: []string{"solo-archivos"}, hacer: (*peticion).espacioProponer,
			ayuda: "Cuánto liberaría borrar las ejecuciones de tareas con más de N días (30), o solo sus archivos. No borra: da el enlace\npara que lo haga una persona que administra."},
	}
}

// enDisco escribe un tamaño como la web: «1,5 MB».
func enDisco(n int64) string {
	v, unidad := float64(n), "B"
	for _, u := range []string{"KB", "MB", "GB"} {
		if v < 1024 {
			break
		}
		v, unidad = v/1024, u
	}
	if unidad == "B" {
		return fmt.Sprintf("%d B", n)
	}
	return strings.Replace(strings.TrimSuffix(fmt.Sprintf("%.1f", v), ".0"), ".", ",", 1) + " " + unidad
}

func (p *peticion) espacioVer() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	return leer(p, base+"/space", nil, func(x struct {
		Total int64 `json:"total_bytes"`
		Parts []struct {
			Key   string `json:"key"`
			Name  string `json:"name"`
			Note  string `json:"note"`
			Bytes int64  `json:"bytes"`
		} `json:"parts"`
		Stale           bool   `json:"stale"`
		CodeNotMeasured bool   `json:"code_not_measured"`
		URL             string `json:"url"`
	}) {
		p.di("Ocupa %s.", enDisco(x.Total))
		for _, c := range x.Parts {
			p.di("  %s", partes(enDisco(c.Bytes), linea(c.Name), linea(c.Note)))
		}
		if x.Stale {
			p.di("jig no contestó: el código es el de la última medida.")
		}
		if x.CodeNotMeasured {
			p.di("El código no se pudo medir y no va en el total.")
		}
		p.di("En la web: %s", linea(x.URL))
	})
}

func (p *peticion) espacioProponer() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	q := url.Values{}
	if v := p.valores["dias"]; v != "" {
		q.Set("days", v)
	}
	if p.marcas["solo-archivos"] {
		q.Set("files_only", "true")
	}
	return leer(p, base+"/space/cleanup", q, func(x struct {
		Days  int    `json:"days"`
		Runs  int    `json:"runs"`
		Files int    `json:"files"`
		Frees int64  `json:"frees_bytes"`
		Batch int    `json:"batch"`
		URL   string `json:"confirm_url"`
	}) {
		p.di("Con más de %d días: %d ejecuciones terminadas y %d archivos; se liberarían %s.", x.Days, x.Runs, x.Files, enDisco(x.Frees))
		if x.Runs > x.Batch {
			p.di("Se borran de %d en %d.", x.Batch, x.Batch)
		}
		p.di("Nada se ha borrado. Lo decide y lo borra una persona que administra: %s", linea(x.URL))
	})
}
