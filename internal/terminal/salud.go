package terminal

// Cómo va la instalación: GET /api/v1/instance/health. Solo para la persona que la administra.

import "net/http"

var ordenSalud = orden{ruta: "instalacion salud", hacer: (*peticion).instalacionSalud,
	ayuda: "Base de datos, jigd, cola, respaldos, disco, memoria, certificado y correo saliente, y qué hacer con lo que esté mal.\nSolo para quien administra la instalación, con un token sin recortar."}

func (p *peticion) instalacionSalud() error {
	type estado struct {
		OK       bool     `json:"ok"`
		Channels []string `json:"channels"`
		Checks   []struct {
			Key    string `json:"key"`
			Name   string `json:"name"`
			State  string `json:"state"`
			Detail string `json:"detail"`
			Remedy string `json:"remedy"`
			Muted  string `json:"muted_until"`
		} `json:"checks"`
	}
	return hecho(p, http.MethodGet, "/api/v1/instance/health", nil, nil, func(x estado) {
		for _, c := range x.Checks {
			p.di("%-8s %s: %s", p.enClaro(c.State), linea(c.Name), linea(c.Detail))
			if c.Remedy != "" {
				p.di("         %s", linea(c.Remedy))
			}
			if c.Muted != "" {
				p.di("         Silenciada hasta %s.", linea(c.Muted))
			}
		}
		if x.OK {
			p.di("No hay nada mal.")
		}
		if len(x.Channels) == 0 {
			p.di("Nadie recibe los avisos: falta el correo saliente o JIGHUB_ALERT_WEBHOOK_URL.")
		}
	})
}
