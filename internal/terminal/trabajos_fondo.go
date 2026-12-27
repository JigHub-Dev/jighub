package terminal

// Trabajos de fondo de la instalación: /api/v1/instance/jobs. Solo para la persona que la administra.

import (
	"net/http"
	"net/url"
)

var ordenTrabajos = orden{ruta: "instalacion trabajos", opts: "--tipo T", valores: []string{"tipo"}, hacer: (*peticion).instalacionTrabajos,
	ayuda: "Las colas de la instalación y los últimos trabajos que se rindieron, sin sus argumentos. Solo para quien administra la\ninstalación, con un token sin recortar."}

var ordenReintentarTrabajos = orden{ruta: "instalacion reintentar-trabajos", opts: "--tipo T", valores: []string{"tipo"}, hacer: (*peticion).instalacionReintentarTrabajos,
	ayuda: "Vuelve a poner en la cola los trabajos descartados de un tipo, o todos sin --tipo. Hazlo cuando la causa esté arreglada.\nSolo para quien administra la instalación, con un token sin recortar que lleve instance.manage."}

func (p *peticion) instalacionTrabajos() error {
	type colas struct {
		Queues []struct {
			Queue string `json:"queue"`
			State string `json:"state"`
			Jobs  int64  `json:"jobs"`
			Since string `json:"since"`
		} `json:"queues"`
		Discarded []struct {
			ID       int64  `json:"id"`
			Kind     string `json:"kind"`
			Attempts int    `json:"attempts"`
			At       string `json:"at"`
		} `json:"discarded"`
		Truncated bool `json:"truncated"`
	}
	var q url.Values
	if tipo := p.valores["tipo"]; tipo != "" {
		q = url.Values{"kind": {tipo}}
	}
	return hecho(p, http.MethodGet, "/api/v1/instance/jobs", q, nil, func(x colas) {
		if len(x.Queues) == 0 {
			p.di("No hay trabajos pendientes ni descartados.")
		}
		for _, c := range x.Queues {
			p.di("cola %s, %s: %d, desde %s", linea(c.Queue), p.enClaro(c.State), c.Jobs, linea(c.Since))
		}
		for _, d := range x.Discarded {
			p.di("descartado %d: %s, %d intentos, %s", d.ID, linea(d.Kind), d.Attempts, linea(d.At))
		}
		if x.Truncated {
			p.di("Hay más descartados: salen los %d últimos. Con --tipo T ves los de un tipo.", len(x.Discarded))
		}
	})
}

func (p *peticion) instalacionReintentarTrabajos() error {
	type hechos struct {
		Retried int `json:"retried"`
		Failed  int `json:"failed"`
	}
	return enBloque(p, http.MethodPost, "/api/v1/instance/jobs/retry", nil, map[string]string{"kind": p.valores["tipo"]}, func(x hechos) {
		p.di("Puestos otra vez en la cola: %d. No se pudieron: %d.", x.Retried, x.Failed)
	})
}
