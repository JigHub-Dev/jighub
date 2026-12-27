package terminal

// Integridad de la instalación: GET y POST /api/v1/instance/integrity y GET …/last. Solo para la persona que la administra.

import "net/http"

var ordenIntegridad = orden{ruta: "instalacion integridad", opts: "[--fondo] [--ultima]", marcas: []string{"fondo", "ultima"}, hacer: (*peticion).instalacionIntegridad,
	ayuda: "Si están los repositorios de los proyectos en jig y los archivos de versiones y paquetes que dice la base, y qué hacer con\nlo que falte; y avisa de archivos y proyectos de jig que sobran. Sin nombres, solo identificadores: con nombres sale en el servidor, «jighub admin integridad». Solo para quien\nadministra la instalación, con un token sin recortar.\nEn una instalación grande: --fondo la arranca sin esperar y --ultima enseña la última que terminó así."}

func (p *peticion) instalacionIntegridad() error {
	type informe struct {
		OK       bool `json:"ok"`
		Complete bool `json:"complete"`
		Groups   []struct {
			Name     string `json:"name"`
			Total    int    `json:"total"`
			Good     int    `json:"good"`
			Bad      int    `json:"bad"`
			Warnings int    `json:"warnings"`
			Remedy   string `json:"remedy"`
			Error    string `json:"error"`
			Problems []struct {
				ID      string `json:"id"`
				Problem string `json:"problem"`
			} `json:"problems"`
		} `json:"groups"`
	}
	diInforme := func(x informe) {
		for _, g := range x.Groups {
			p.di("%s: %d revisados, %d bien, %d mal, %d avisos", linea(g.Name), g.Total, g.Good, g.Bad, g.Warnings)
			if g.Error != "" {
				p.di("  sin revisar: %s", linea(g.Error))
			}
			for _, q := range g.Problems {
				if q.ID == "" {
					q.ID = p.tr("(el nombre sale en el servidor)")
				}
				p.di("  %s %s", linea(q.Problem), linea(q.ID))
			}
			if mas := g.Bad + g.Warnings - len(g.Problems); mas > 0 && len(g.Problems) > 0 {
				p.di("  Hay más: %d que no se enumeran.", mas)
			}
			if g.Bad+g.Warnings > 0 {
				p.di("  %s", linea(g.Remedy))
			}
		}
		switch {
		case !x.OK:
			p.di("Faltan cosas o están dañadas.")
		case !x.Complete:
			p.di("Nada perdido en lo revisado, pero no se revisó todo.")
		default:
			p.di("Todo lo que dice la base está.")
		}
	}
	const ruta = "/api/v1/instance/integrity"
	switch {
	case p.marcas["fondo"] && p.marcas["ultima"]:
		return uso("--fondo o --ultima, no las dos.")
	case p.marcas["fondo"]:
		return hecho(p, http.MethodPost, ruta, nil, nil, func(x struct {
			Started bool `json:"started"`
		}) {
			if x.Started {
				p.di("Comprobación en marcha. Cuando termine: jh instalacion integridad --ultima")
			} else {
				p.di("Ya había una en marcha.")
			}
		})
	case p.marcas["ultima"]:
		return hecho(p, http.MethodGet, ruta+"/last", nil, nil, func(x struct {
			Running    bool     `json:"running"`
			FinishedAt string   `json:"finished_at"`
			Report     *informe `json:"report"`
		}) {
			if x.Running {
				p.di("Hay una comprobación en marcha.")
			}
			if x.Report == nil {
				p.di("Todavía no terminó ninguna en segundo plano.")
				return
			}
			p.di("Terminada: %s", linea(x.FinishedAt))
			diInforme(*x.Report)
		})
	}
	return hecho(p, http.MethodGet, ruta, nil, nil, diInforme)
}
