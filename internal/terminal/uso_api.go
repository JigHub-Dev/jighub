package terminal

// Uso de la API: GET /api/v1/user/usage (docs/diseno/uso-de-la-api.md). Solo lo de la cuenta de quien pregunta.

import (
	"net/http"
	"net/url"
	"strconv"
)

func ordenesUsoAPI() []orden {
	return []orden{{ruta: "uso api", opts: "[--dias N]", valores: []string{"dias"}, hacer: (*peticion).usoAPI,
		ayuda: "Peticiones, errores y rechazos por límite de cada token tuyo y cada aplicación que autorizaste, con sus rutas más usadas.\nHace falta un token sin recortar."}}
}

type usoAPIJSON struct {
	Days  int    `json:"days"`
	Since string `json:"since"`
	Data  []struct {
		Kind        string `json:"kind"`
		Name        string `json:"name"`
		Ended       bool   `json:"ended"`
		Requests    int64  `json:"requests"`
		Errors      int64  `json:"errors"`
		RateLimited int64  `json:"rate_limited"`
		Routes      []struct {
			Route       string `json:"route"`
			Requests    int64  `json:"requests"`
			Errors      int64  `json:"errors"`
			RateLimited int64  `json:"rate_limited"`
		} `json:"routes"`
	} `json:"data"`
}

func (p *peticion) usoAPI() error {
	q := url.Values{}
	if v, ok := p.valores["dias"]; ok {
		n, err := numero(v, "--dias")
		if err != nil {
			return err
		}
		q.Set("days", strconv.FormatUint(n, 10))
	}
	return hecho(p, http.MethodGet, "/api/v1/user/usage", q, nil, p.pintarUso)
}

// pintarUso enseña las cifras por token y aplicación, propias o de un agente.
func (p *peticion) pintarUso(x usoAPIJSON) {
	p.di("Uso de la API en los últimos %d días (desde %s).", x.Days, linea(x.Since))
	if len(x.Data) == 0 {
		p.di("No hay peticiones contadas.")
	}
	for _, s := range x.Data {
		tipo := "token"
		if s.Kind == "app" {
			tipo = p.tr("aplicación")
		}
		fin := ""
		if s.Ended {
			fin = " (terminado)"
		}
		p.di("%s %s%s: %d peticiones, %d errores, %d rechazadas por límite", tipo, linea(s.Name), fin, s.Requests, s.Errors, s.RateLimited)
		for _, r := range s.Routes {
			p.di("  %s: %d, %d errores, %d rechazadas", linea(r.Route), r.Requests, r.Errors, r.RateLimited)
		}
	}
}
